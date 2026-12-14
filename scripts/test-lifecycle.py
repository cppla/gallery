#!/usr/bin/env python3
"""Lifecycle and resumable-transfer checks in an isolated native/Docker service."""
import argparse
import hashlib
import http.client
import io
import json
import os
from pathlib import Path
import runpy
import secrets
import shutil
import socket
import subprocess
import tempfile
import time
import urllib.error
import urllib.parse
import uuid
import zipfile

BASE = runpy.run_path(str(Path(__file__).with_name('test-deployment.py')))
Suite, png, item = BASE['Suite'], BASE['png'], BASE['item']
CHUNK = 8 * 1024 * 1024
ALGORITHM = 'sha256-chunks-v1'


def fingerprint(content):
    return hashlib.sha256(b''.join(hashlib.sha256(content[offset:offset+CHUNK]).digest()
                                  for offset in range(0, len(content), CHUNK))).hexdigest()


class Service:
    def __init__(self, args, folder):
        self.args, self.folder = args, folder
        self.data, self.state = folder / 'data', folder / 'state'
        self.data.mkdir(mode=0o777); self.data.chmod(0o777)
        self.state.mkdir(mode=0o700)
        (self.data / 'scoped').mkdir(mode=0o777); (self.data / 'scoped').chmod(0o777)
        self.name = 'gallery-lifecycle-' + uuid.uuid4().hex[:12]
        self.password = secrets.token_urlsafe(24)
        self.other_password = secrets.token_urlsafe(24)
        self.viewer_password = secrets.token_urlsafe(24)
        self.scoped_password = secrets.token_urlsafe(24)
        self.denied_password = secrets.token_urlsafe(24)
        self.process = self.output = None
        self.container = False
        self.data_volume = None
        self.skipped_checks = []
        self.record_checks_storage = None
        self.log = folder / 'service.log'
        with socket.socket() as sock:
            sock.bind(('127.0.0.1', args.port)); self.port = sock.getsockname()[1]
        self.base = f'http://127.0.0.1:{self.port}'
        self.suite = Suite(self.base, 'admin', self.password)
        self.other = Suite(self.base, 'other', self.other_password)
        self.viewer = Suite(self.base, 'viewer', self.viewer_password)
        self.scoped = Suite(self.base, 'scoped', self.scoped_password)
        self.denied = Suite(self.base, 'denied', self.denied_password)
        for client in (self.other, self.viewer, self.scoped, self.denied):
            self.suite.private_values.extend(client.private_values)
        users = {'other': {'password': self.other_password, 'allow_all': True},
                 'viewer': {'password': self.viewer_password},
                 'scoped': {'password': self.scoped_password, 'root': 'scoped', 'allow_all': True},
                 'denied': {'password': self.denied_password, 'root': 'scoped',
                            'allow_all': True, 'allow_file': False}}
        self.env = {'GALLERY_ROOT': '/data' if args.mode == 'docker' else str(self.data),
                    'GALLERY_STATE_DIR': '/tmp/gallery-state' if args.mode == 'docker' else str(self.state),
                    'GALLERY_LISTEN': ':8080' if args.mode == 'docker' else f'127.0.0.1:{self.port}',
                    'GALLERY_USERNAME': 'admin', 'GALLERY_PASSWORD': self.password,
                    'GALLERY_USERS': json.dumps(users), 'GALLERY_ALLOW_ALL': 'true',
                    'GALLERY_ALLOW_SETTINGS': 'false', 'GALLERY_CACHE_MAX_BYTES': '32768',
                    'GALLERY_CACHE_MAX_AGE_HOURS': '24', 'GALLERY_TRASH_MAX_BYTES': str(64 << 20),
                    'GALLERY_UPLOAD_MAX_FILESIZE': str(1 << 30),
                    'GALLERY_MAX_REQUEST_BYTES': str(1 << 30),
                    'GALLERY_UPLOAD_RESUME_MAX_BYTES': str(64 << 20),
                    'GALLERY_IMAGE_RESIZE_DIMENSIONS': '320'}
        self.envfile = folder / 'test.env'
        self.envfile.write_text(''.join(f'{key}={value}\n' for key, value in self.env.items()))
        self.envfile.chmod(0o600)

    def start(self):
        if self.args.mode == 'docker':
            mount = (f'type=volume,src={self.data_volume},dst=/data' if self.data_volume
                     else f'type=bind,src={self.data},dst=/data')
            subprocess.run(['docker', 'run', '--detach', '--name', self.name, '--read-only',
                            '--cap-drop=ALL', '--security-opt=no-new-privileges', '--tmpfs',
                            '/tmp:rw,noexec,nosuid,size=128m,mode=1777', '--publish',
                            f'127.0.0.1:{self.port}:8080', '--mount', mount,
                            '--env-file', str(self.envfile), self.args.image],
                           check=True, stdout=subprocess.DEVNULL)
            self.container = True
        else:
            env = {key: value for key, value in os.environ.items() if not key.startswith('GALLERY_')}
            env.update(self.env)
            self.output = self.log.open('ab')
            self.process = subprocess.Popen([str(Path(self.args.binary).resolve())], env=env,
                                            stdout=self.output, stderr=subprocess.STDOUT)
        deadline = time.monotonic() + 40
        while True:
            try:
                if self.suite.request('/healthz', auth=False, timeout=2)[0] == 200:
                    return
            except (OSError, urllib.error.URLError):
                pass
            if time.monotonic() >= deadline:
                raise RuntimeError('Isolated lifecycle service did not start')
            time.sleep(0.1)

    def logs(self):
        if self.container:
            return subprocess.check_output(['docker', 'logs', self.name], stderr=subprocess.STDOUT,
                                           text=True, timeout=10)
        return self.log.read_text(errors='replace') if self.log.exists() else ''

    def stop(self, crash=False):
        if self.container:
            subprocess.run(['docker', 'rm', '--force', self.name], check=True,
                           stdout=subprocess.DEVNULL)
            self.container = False
            if not crash:
                # The service may already have exited (notably after SIGTERM),
                # so docker exec cannot prepare its private files for removal.
                # Mount only this generated fixture in a separate helper. Never
                # relax permissions during a crash/recreate persistence check.
                mount = (f'type=volume,src={self.data_volume},dst=/data' if self.data_volume
                         else f'type=bind,src={self.data},dst=/data')
                subprocess.run(['docker', 'run', '--rm', '--user', '0:0', '--read-only',
                                '--network', 'none', '--cap-drop=ALL', '--cap-add=FOWNER',
                                '--cap-add=DAC_OVERRIDE', '--security-opt=no-new-privileges',
                                '--mount', mount, '--entrypoint', 'chmod', self.args.image,
                                '-R', 'a+rwX', '/data'], check=True,
                               stdout=subprocess.DEVNULL, timeout=30)
        if self.process:
            self.process.kill() if crash else self.process.terminate()
            try:
                self.process.wait(timeout=10)
            except subprocess.TimeoutExpired:
                self.process.kill(); self.process.wait()
            self.process = None
        if self.output:
            self.output.close(); self.output = None

    def recreate(self):
        self.stop(crash=True)
        # Emulate the documented ephemeral state directory even for native runs.
        shutil.rmtree(self.state); self.state.mkdir(mode=0o700)
        self.start()


def begin(s, filename, content, **extra):
    payload = {'filename': filename, 'size': len(content), 'fingerprint': fingerprint(content),
               'fingerprint_algorithm': ALGORITHM, **extra}
    return s.json_ok('initialize ' + filename, s.api('upload_init', payload=payload))


def send_chunk(s, upload_id, offset, content):
    route = '/api/upload_chunk?' + urllib.parse.urlencode({'id': upload_id, 'offset': offset})
    return s.request(route, content, 'POST', headers={'Content-Type': 'application/octet-stream'})


def get_status(s, upload_id):
    return s.json_ok('read upload offset and completion receipt', s.api('upload_status', id=upload_id))


def complete(s, upload_id):
    return s.json_ok('commit resumable file', s.api('upload_complete', id=upload_id))


def acknowledge(s, upload_id):
    payload = s.json_ok('acknowledge completed receipt after client reconciliation', s.api('upload_ack', id=upload_id))
    s.expect('acknowledgment is persisted without deleting the final file', payload.get('acknowledged') is True)
    return payload


def run_record_permission_checks(service):
    """Exercise file aliases and escaped private records over real HTTP."""
    s = service.suite
    filename = 'alias-permission.txt'
    marker = b'0123456789 scoped alias content'
    (service.data / 'scoped' / filename).write_bytes(marker)
    routes = (('API', '/api/file?' + urllib.parse.urlencode({'file': filename})),
              ('direct', '/' + urllib.parse.quote(filename)))
    for kind, route in routes:
        for method in ('GET', 'HEAD'):
            status, _, body = service.denied.request(route, method=method)
            s.expect(f'explicit allow_file=false denies {kind} {method}',
                     status == 403 and marker not in body and (method != 'HEAD' or not body))
        status, _, body = service.scoped.request(route, method='GET')
        s.expect(f'allowed scoped user reads exact bytes through {kind} URL',
                 status == 200 and body == marker)
        status, headers, body = service.scoped.request(route, method='GET', headers={'Range': 'bytes=2-4'})
        s.expect(f'allowed scoped user retains {kind} Range semantics',
                 status == 206 and body == marker[2:5]
                 and BASE['header_value'](headers, 'Content-Range') == f'bytes 2-4/{len(marker)}')
        status, headers, body = service.scoped.request(route, method='HEAD')
        s.expect(f'allowed scoped user retains {kind} HEAD semantics',
                 status == 200 and not body
                 and BASE['header_value'](headers, 'Content-Length') == str(len(marker)))
    status, headers, body = service.scoped.request(routes[1][1], body={}, method='POST')
    s.expect('direct file POST is rejected without sending file bytes',
             status == 405 and marker not in body
             and BASE['header_value'](headers, 'Allow') == 'GET, HEAD')

    if service.args.mode == 'docker' and os.uname().sysname == 'Darwin':
        # Docker Desktop's host share can create/stat this path but fails even
        # a plain `cat` with ENAMETOOLONG because of macOS PATH_MAX. Exercise
        # the complete Linux lifecycle on an isolated native Docker volume;
        # the permission checks above still run on the regular host bind mount.
        folder = service.folder / 'linux-records'
        folder.mkdir(mode=0o755)
        args = argparse.Namespace(**vars(service.args)); args.port = 0
        isolated = Service(args, folder)
        isolated.data_volume = isolated.name + '-data'
        service.record_checks_storage = 'docker-volume (macOS host path limit)'
        subprocess.run(['docker', 'volume', 'create', isolated.data_volume],
                       check=True, stdout=subprocess.DEVNULL)
        print('INFO long-path record checks use an isolated Linux Docker volume', flush=True)
        try:
            isolated.start()
            run_escaped_record_checks(isolated)
            s.checks.extend(isolated.suite.checks)
        except Exception:
            print(BASE['safe_service_logs'](isolated.logs()[-16000:], isolated.suite.private_values))
            raise
        finally:
            try:
                isolated.stop()
            finally:
                subprocess.run(['docker', 'volume', 'rm', isolated.data_volume],
                               check=True, stdout=subprocess.DEVNULL)
    else:
        service.record_checks_storage = 'host-bind' if service.args.mode == 'docker' else 'native'
        run_escaped_record_checks(service)


def run_escaped_record_checks(service):
    s = service.suite

    def record_size(relative):
        # Private directories are owned by the service UID in Docker. Inspect
        # only the short manifest path inside that container, without changing
        # permissions or opening the much longer user-facing path on the host.
        if service.args.mode == 'docker':
            return int(subprocess.check_output(
                ['docker', 'exec', service.name, 'stat', '-c', '%s', '/data/' + relative],
                text=True, timeout=10).strip())
        return (service.data / relative).stat().st_size

    filename = 'escaped-record.txt'
    relative = '/'.join(['&' * 100] * 28 + [filename])
    content = b'Escaped record survives upload, restart, trash, and restore.\x00\xff\n'
    transfer = begin(s, filename, content, relativePath=relative)
    upload_id = transfer['id']
    s.expect('escaped upload manifest exceeds the previous 16 KiB reader limit',
             record_size(f'.gallery-uploads/{upload_id}/record.json') > 16 << 10)
    current = get_status(s, upload_id)
    s.expect('large escaped upload manifest remains readable', current['offset'] == 0)
    service.recreate()
    current = get_status(s, upload_id)
    s.expect('large escaped upload manifest survives service recreation', current['offset'] == 0)
    ordinary = begin(s, 'after-large-record.txt', b'ordinary upload')
    s.expect('large private record does not block an unrelated upload initialization', ordinary['offset'] == 0)
    s.json_ok('cancel unrelated upload fixture', s.api('upload_cancel', id=ordinary['id']))

    if service.args.mode == 'binary' and os.uname().sysname == 'Darwin':
        # macOS PATH_MAX is shorter than this Linux-supported path. Keep the
        # manifest/restart regression here, and explicitly report that creating
        # the actual path and trash lifecycle are verified only on Linux.
        s.json_ok('cancel large manifest without creating an overlong macOS path',
                  s.api('upload_cancel', id=upload_id))
        status, _, _ = s.api('upload_status', id=upload_id)
        s.expect('large manifest cancellation removes its private record', status == 404)
        skipped = ('Long escaped-path completion and trash restore: skipped on native macOS '
                   'because of PATH_MAX; Docker and native Linux execute the full lifecycle.')
        service.skipped_checks.append(skipped)
        print('SKIP ' + skipped, flush=True)
        return

    received = s.json_ok('receive long escaped-path upload bytes', send_chunk(s, upload_id, 0, content))
    s.expect('escaped-path chunk persists its complete offset', received['offset'] == len(content))
    committed = complete(s, upload_id)
    s.expect('escaped-path upload commits to its intended filename', committed['path'] == relative)
    acknowledge(s, upload_id)
    s.expect('completed escaped upload receipt still exercises the large-record boundary',
             record_size(f'.gallery-uploads/{upload_id}/record.json') > 16 << 10)
    status, _, body = s.api('download', method='GET', file=relative)
    s.expect('completed escaped-path download preserves exact binary bytes', status == 200 and body == content,
             f'HTTP {status}, response {body[:250]!r}')
    s.json_ok('delete long escaped path into recycle bin', s.api('delete', items=[item(relative)]))
    status, _, body = s.api('file', method='GET', file=relative)
    s.expect('recycled long-path file disappears from live downloads', status != 200 and body != content)
    trash = s.json_ok('list recycle bin containing a large escaped record', s.api('trash_list'))
    record = next((entry for entry in trash['items'] if entry['path'] == relative), None)
    s.expect('recycle listing preserves the full escaped original path', record is not None)
    record_id = record['id']
    s.expect('escaped trash manifest exceeds the previous 16 KiB reader limit',
             record_size(f'.gallery-trash/{record_id}/metadata.json') > 16 << 10)
    service.recreate()
    receipt = get_status(s, upload_id)
    s.expect('large completed receipt and acknowledgment survive recreation',
             receipt.get('completed') is True and receipt.get('acknowledged') is True
             and receipt.get('path') == relative)
    trash = s.json_ok('read large escaped trash record after service recreation', s.api('trash_list'))
    s.expect('large trash record retains its identity and path after recreation',
             any(entry['id'] == record_id and entry['path'] == relative for entry in trash['items']))
    s.json_ok('restore long escaped original path after recreation', s.api('trash_restore', id=record_id))
    status, _, body = s.api('download', method='GET', file=relative)
    s.expect('restored long-path download preserves exact binary bytes', status == 200 and body == content,
             f'HTTP {status}, response {body[:250]!r}')


def run_archive_preview_checks(service):
    s = service.suite
    base = service.data / 'archive-order'
    (base / 'folder').mkdir(parents=True)
    (base / 'folder' / 'one.txt').write_bytes(b'ONE')
    (base / 'folder' / 'two.txt').write_bytes(b'TWO')
    parent = item('archive-order/folder', True)
    child = item('archive-order/folder/one.txt')
    expected = {'folder/one.txt': b'ONE', 'folder/two.txt': b'TWO'}
    for label, selection in [('parent first', [parent, child]), ('child first', [child, parent])]:
        status, _, body = s.api('download_selection_zip', method='GET', items=json.dumps(selection))
        s.expect('nested ZIP selection succeeds: ' + label, status == 200)
        with zipfile.ZipFile(io.BytesIO(body)) as archive:
            names = [entry.filename.rstrip('/') for entry in archive.infolist()]
            s.expect('nested ZIP has no duplicate paths: ' + label, len(names) == len(set(names)))
            files = [entry for entry in archive.infolist() if not entry.is_dir()]
            s.expect('nested ZIP has the exact file count: ' + label, len(files) == len(expected))
            actual = {entry.filename: archive.read(entry) for entry in files}
            s.expect('nested ZIP preserves directory paths and bytes: ' + label, actual == expected)
    s.expect('ZIP selection leaves original contents unchanged',
             (base / 'folder' / 'one.txt').read_bytes() == b'ONE'
             and (base / 'folder' / 'two.txt').read_bytes() == b'TWO')
    album = service.data / 'preferred-cover'
    album.mkdir()
    # The ordinary generated PNG is larger than 1x1, so fallback placeholders
    # cannot accidentally satisfy these exact-byte comparisons.
    (album / 'cover.jpg').write_bytes(png(width=64, height=32))
    (album / 'fallback.png').write_bytes(png(width=32, height=64))
    for number in range(320):
        (album / f'entry-{number:04d}.txt').write_text('fixture')
    direct = s.api('file', method='GET', file='preferred-cover/cover.jpg', resize='320')
    first = s.api('preview', method='GET', dir='preferred-cover')
    second = s.api('preview', method='GET', dir='preferred-cover')
    s.expect('folder preview prefers configured cover and retains cached bytes',
             direct[0] == first[0] == second[0] == 200 and direct[2] == first[2] == second[2])
    (album / 'cover.jpg').unlink()
    fallback = s.api('file', method='GET', file='preferred-cover/fallback.png', resize='320')
    preview = s.api('preview', method='GET', dir='preferred-cover')
    s.expect('folder preview retains fallback with unrelated text entries',
             fallback[0] == preview[0] == 200 and fallback[2] == preview[2])
    empty = service.data / 'empty-cover'
    empty.mkdir()
    status, _, body = s.api('preview', method='GET', dir='empty-cover')
    s.expect('empty folder retains JPEG placeholder', status == 200 and body[:2] == b'\xff\xd8')



def run_archive_filename_checks(service):
    """Upload and restore the same safe filenames through both upload protocols."""
    s = service.suite
    source, restored = 'filename-roundtrip', 'restored-names'
    for directory in (source, restored):
        s.json_ok('create archive filename fixture ' + directory,
                  s.api('new_folder', items=[item('', True)], name=directory))
    names = ('report..txt', 'a#b.txt', '中文 相册 01.txt', ' leading and trailing . ')
    expected = {}
    for resumable in (False, True):
        prefix = 'resumed #' if resumable else 'multipart #'
        for index, name in enumerate(names):
            relative = prefix + '/nested..dir/' + name
            # This file crosses the frontend resume threshold and one chunk.
            content = (bytes(range(256)) * ((CHUNK + (1 << 20)) // 256)
                       if resumable and index == 0 else (name.encode() + b'\0\xff'))
            expected[source + '/' + relative] = content
            if resumable:
                transfer = begin(s, name, content, dir=source, relativePath=relative)
                upload_id = transfer['id']
                first = min(CHUNK, len(content))
                s.json_ok('persist safe-name resume chunk ' + name,
                          send_chunk(s, upload_id, 0, content[:first]))
                if index == 0:
                    service.recreate()
                    s.expect('safe-name resume record survives service recreation',
                             get_status(s, upload_id)['offset'] == first)
                if first < len(content):
                    s.json_ok('continue safe-name upload after restart',
                              send_chunk(s, upload_id, first, content[first:]))
                completed = complete(s, upload_id)
                s.expect('resumable upload preserves the exact safe path ' + name,
                         completed['path'] == source + '/' + relative)
                acknowledge(s, upload_id)
            else:
                uploaded = s.json_ok('multipart upload accepts safe filename ' + name,
                                     s.upload(source, name, content, relative=relative))
                s.expect('multipart upload preserves the exact safe path ' + name,
                         uploaded['path'] == source + '/' + relative)
    result = s.json_ok('create ZIP containing uploaded safe names',
                       s.api('zip', items=[item(source, True)], name='names-roundtrip.zip'))
    status, _, body = s.api('download', method='GET', file=result['path'])
    s.expect('download generated safe-name ZIP', status == 200)
    with zipfile.ZipFile(io.BytesIO(body)) as archive:
        files = [member for member in archive.infolist() if not member.is_dir()]
        actual = {member.filename: archive.read(member) for member in files}
        s.expect('ZIP preserves exact filenames, file count and binary content',
                 len(files) == len(expected) and actual == expected)
    s.json_ok('extract self-generated ZIP with uploaded safe names',
              s.api('unzip', items=[item(result['path'])], dir=restored))
    for name, content in expected.items():
        for location in (name, restored + '/' + name):
            status, _, body = s.api('download', method='GET', file=location)
            s.expect('source/restored safe-name bytes match ' + location,
                     status == 200 and hashlib.sha256(body).digest() == hashlib.sha256(content).digest())

    # A safe special name before an unsafe member must not become partial output.
    guard = b'existing file must survive rejected ZIP'
    s.json_ok('upload archive preflight guard', s.upload(restored, 'guard.txt', guard))
    data = io.BytesIO()
    with zipfile.ZipFile(data, 'w') as archive:
        archive.writestr('guard.txt', b'wrong replacement')
        archive.writestr('safe#new.txt', b'must not appear')
        archive.writestr('../escape.txt', b'forbidden')
    s.json_ok('upload unsafe ZIP fixture', s.upload('', 'unsafe-names.zip', data.getvalue()))
    status, _, _ = s.api('unzip', items=[item('unsafe-names.zip')], dir=restored)
    s.expect('parent traversal ZIP remains rejected', status == 400)
    status, _, body = s.api('download', method='GET', file=restored + '/guard.txt')
    s.expect('rejected ZIP leaves existing content intact', status == 200 and body == guard)
    status, _, _ = s.api('file', method='GET', file=restored + '/safe#new.txt')
    s.expect('rejected ZIP does not publish earlier safe members', status == 404)


def run_trash_capacity_checks(service):
    """Exercise byte-quota changes without transferring or allocating 11 GiB."""
    s = service.suite
    filename = 'trash-capacity-sparse.bin'
    source = service.data / filename
    size = (11 << 30) + 17
    first, last = b'gallery sparse first marker', b'gallery sparse last marker'
    with source.open('xb') as file:
        file.truncate(size)
        file.write(first)
        file.seek(size - len(last)); file.write(last)
    source.chmod(0o644)
    original = source.stat()
    s.expect('large recycle fixture is sparse rather than an 11 GiB allocation',
             original.st_size == size and original.st_blocks * 512 < (1 << 20))

    def source_intact():
        current = source.stat()
        with source.open('rb') as file:
            start = file.read(len(first)); file.seek(size - len(last)); end = file.read(len(last))
        return (current.st_size == size and (current.st_dev, current.st_ino) ==
                (original.st_dev, original.st_ino) and start == first and end == last)

    def payload_size(relative):
        if service.args.mode == 'docker':
            return int(subprocess.check_output(
                ['docker', 'exec', service.name, 'stat', '-c', '%s', '/data/' + relative],
                text=True, timeout=10).strip())
        return (service.data / relative).stat().st_size

    def reconfigure_capacity(value):
        if value is None:
            service.env.pop('GALLERY_TRASH_MAX_BYTES', None)
        else:
            service.env['GALLERY_TRASH_MAX_BYTES'] = str(value)
        # The existing private env file is the only source of these Docker
        # options; native start also clears inherited GALLERY_* variables.
        service.envfile.write_text(''.join(f'{key}={value}\n' for key, value in service.env.items()))
        service.envfile.chmod(0o600)
        service.recreate()

    before = s.json_ok('read explicit recycle capacity before sparse-file check', s.api('trash_list'))
    s.expect('existing explicit 64 MiB recycle limit remains effective', before['max_bytes'] == 64 << 20)
    status, _, body = s.api('delete', items=[item(filename)])
    s.expect('explicit byte quota rejects a larger file without losing its source',
             status == 400 and b'Recycle bin capacity exceeded' in body and source_intact())
    rejected = s.json_ok('inspect recycle bin after explicit quota rejection', s.api('trash_list'))
    s.expect('quota rejection neither adds a record nor removes previous records',
             rejected['bytes'] == before['bytes']
             and {entry['id'] for entry in rejected['items']} == {entry['id'] for entry in before['items']})

    reconfigure_capacity(None)
    default = s.json_ok('read recycle capacity without a capacity environment variable', s.api('trash_list'))
    s.expect('omitted recycle capacity defaults to unlimited while retention and item limits remain',
             'GALLERY_TRASH_MAX_BYTES' not in service.env and default['max_bytes'] == 0
             and default['retention_hours'] == 720 and default['max_items'] == 10000)
    s.json_ok('recycle an 11 GiB sparse file with default unlimited capacity',
              s.api('delete', items=[item(filename)]))
    s.expect('large recycled file disappears from its live path', not source.exists())
    trash = s.json_ok('list the large file with unlimited recycle capacity', s.api('trash_list'))
    record = next((entry for entry in trash['items'] if entry['path'] == filename), None)
    s.expect('unlimited recycle stats preserve the large logical file size',
             record is not None and record['size'] == size and trash['max_bytes'] == 0
             and trash['bytes'] == default['bytes'] + size)
    record_id = record['id']
    s.expect('large recycle payload remains present in the private data mount',
             payload_size(f'.gallery-trash/{record_id}/payload') == size)

    service.recreate()
    trash = s.json_ok('large recycle record survives full process/container recreation', s.api('trash_list'))
    s.expect('recreated service retains default unlimited capacity and the same large record',
             trash['max_bytes'] == 0 and any(entry['id'] == record_id and entry['size'] == size
                                            for entry in trash['items']))
    s.json_ok('restore the large sparse file after recreation', s.api('trash_restore', id=record_id))
    s.expect('large restoration preserves size inode and both marker bytes', source_intact())
    for label, offset, marker in [('first', 0, first), ('last', size - len(last), last)]:
        status, headers, body = s.request('/api/file?' + urllib.parse.urlencode({'file': filename}),
                                         headers={'Range': f'bytes={offset}-{offset + len(marker) - 1}'})
        s.expect('large restored file serves only the ' + label + ' marker range',
                 status == 206 and body == marker and BASE['header_value'](headers, 'Content-Range')
                 == f'bytes {offset}-{offset + len(marker) - 1}/{size}')
    restored = s.json_ok('inspect recycle state after large restoration', s.api('trash_list'))
    s.expect('large restore removes only its own recycle record and byte charge',
             restored['bytes'] == default['bytes']
             and {entry['id'] for entry in restored['items']} == {entry['id'] for entry in default['items']})

    reconfigure_capacity(0)
    explicit = s.json_ok('read explicit zero recycle capacity after recreation', s.api('trash_list'))
    s.expect('explicit zero means unlimited rather than disabling recycle admission', explicit['max_bytes'] == 0)
    small_name, small_content = 'trash-capacity-explicit-zero.txt', b'explicit zero retains this original'
    s.json_ok('upload an explicit-zero recycle fixture', s.upload('', small_name, small_content))
    s.json_ok('delete a file with an explicit zero byte limit', s.api('delete', items=[item(small_name)]))
    explicit = s.json_ok('find the explicit-zero recycle record', s.api('trash_list'))
    small = next(entry for entry in explicit['items'] if entry['path'] == small_name)
    service.recreate()
    s.json_ok('restore the explicit-zero recycle record after recreation',
              s.api('trash_restore', id=small['id']))
    status, _, body = s.api('file', method='GET', file=small_name)
    s.expect('explicit-zero recycle and recreation preserve the original bytes',
             status == 200 and body == small_content)


def run_checks(service):
    s = service.suite
    version = s.json_ok('public build version', s.request('/api/version', auth=False))
    s.expect('version information names Gallery and includes revision/time fields',
             version.get('service') == 'gallery' and bool(version.get('version'))
             and 'revision' in version and 'build_time' in version)
    stats = s.json_ok('administrator cache statistics with settings disabled', s.request('/api/cache_stats'))
    s.expect('cache deployment budget is reported', stats['max_bytes'] == 32768)
    status, _, _ = service.other.request('/api/cache_stats')
    s.expect('non-administrator cannot inspect deployment cache', status == 403)
    for number in range(24):
        name = f'cache-{number}.png'
        (service.data / name).write_bytes(png(width=800+number, height=400))
        status, _, body = s.api('file', method='GET', file=name, resize='320')
        s.expect(f'bounded cache thumbnail {number}', status == 200 and len(body) > 50)
    stats = s.json_ok('cache budget after generation', s.request('/api/cache_stats'))
    s.expect('cache evicts entries within configured total bytes',
             0 < stats['bytes'] <= 32768 and 0 < stats['files'] < 24)

    marker = b'persist this deleted document through a fresh container'
    (service.data / 'recover.txt').write_bytes(marker)
    s.json_ok('delete into recycle bin', s.api('delete', items=[item('recover.txt')]))
    s.expect('deleted item disappears from live files', not (service.data / 'recover.txt').exists())
    trash = s.json_ok('list recycle bin', s.api('trash_list'))
    record = next(entry for entry in trash['items'] if entry['path'] == 'recover.txt')
    foreign = service.other.json_ok('other account recycle bin', service.other.api('trash_list'))
    s.expect('recycle bin entries remain bound to their owner', not foreign['items'])
    status, _, _ = service.other.api('trash_restore', id=record['id'])
    s.expect('other account cannot restore a known recycle ID', status != 200)
    status, _, _ = s.api('file', method='GET', file='.gallery-trash/' + record['id'] + '/metadata.json')
    s.expect('recycle storage cannot be downloaded', status != 200)

    content = bytes(range(256)) * (CHUNK // 256 * 2) + b'last short block'
    transfer = begin(s, 'resumed.bin', content)
    s.expect('resume protocol advertises bounded binary chunks',
             transfer['chunk_size'] == CHUNK and transfer['offset'] == 0
             and transfer['fingerprint_algorithm'] == ALGORITHM)
    upload_id = transfer['id']
    status, _, _ = s.api('upload_ack', id=upload_id)
    s.expect('incomplete upload cannot be acknowledged', status == 409)
    out = s.json_ok('persist first binary chunk', send_chunk(s, upload_id, 0, content[:CHUNK]))
    s.expect('only acknowledged bytes advance offset', out['offset'] == CHUNK)
    s.expect('partial file remains unpublished', not (service.data / 'resumed.bin').exists())
    status, _, _ = s.api('file', method='GET', file='.gallery-uploads/' + upload_id + '/data')
    s.expect('partial payload is never a download route', status != 200)
    for foreign_client in (service.other, service.scoped):
        status, _, _ = foreign_client.api('upload_status', id=upload_id)
        s.expect('known upload ID cannot cross account or root', status == 404)
        status, _, _ = foreign_client.api('upload_ack', id=upload_id)
        s.expect('another account cannot acknowledge a known upload ID', status == 404)
    status, _, _ = service.viewer.api('upload_status', id=upload_id)
    s.expect('resumable status requires current upload permission', status == 403)
    status, _, _ = send_chunk(s, upload_id, 0, b'wrong offset')
    s.expect('stale offset cannot overwrite committed chunk', status == 409)

    service.recreate()
    s.expect('process/container recreation discards ephemeral state',
             service.suite.request('/healthz', auth=False)[0] == 200)
    current = get_status(s, upload_id)
    s.expect('resume offset survives fresh ephemeral state', current['offset'] == CHUNK)
    trash = s.json_ok('recycle bin survives service recreation', s.api('trash_list'))
    s.expect('deleted document still has its original recycle record',
             any(entry['id'] == record['id'] for entry in trash['items']))
    s.json_ok('restore original after recreation', s.api('trash_restore', id=record['id']))
    s.expect('restoration preserves exact original bytes', (service.data / 'recover.txt').read_bytes() == marker)
    s.json_ok('trash document again', s.api('delete', items=[item('recover.txt')]))
    record = next(entry for entry in s.json_ok('find new recycle record', s.api('trash_list'))['items']
                  if entry['path'] == 'recover.txt')
    # Build the conflicting file through the same service/filesystem view,
    # rather than racing host-share directory propagation after deletion.
    s.json_ok('create conflicting live file', s.api('new_file', items=[item('', True)], name='recover.txt'))
    s.json_ok('write conflicting live contents', s.api('text_edit', items=[item('recover.txt')], text='replacement must survive'))
    status, _, body = s.api('trash_restore', id=record['id'])
    s.expect('restore conflict preserves current file', status == 409
             and (service.data / 'recover.txt').read_bytes() == b'replacement must survive',
             f'HTTP {status}, response {body[:200]!r}')
    s.json_ok('permanently delete selected recycle record', s.api('trash_delete', id=record['id']))
    s.expect('permanent recycle deletion leaves replacement unchanged',
             (service.data / 'recover.txt').read_bytes() == b'replacement must survive')

    # Send a deliberately incomplete raw HTTP body, then disconnect. The earlier
    # acknowledged chunk must survive while the partial new bytes are rolled back.
    connection = http.client.HTTPConnection('127.0.0.1', service.port, timeout=3)
    connection.putrequest('POST', '/api/upload_chunk?' + urllib.parse.urlencode({'id': upload_id, 'offset': CHUNK}))
    connection.putheader('Authorization', s.authorization)
    connection.putheader('Content-Type', 'application/octet-stream')
    connection.putheader('Content-Length', '4096')
    connection.endheaders(b'only a small interrupted part')
    connection.close()
    deadline = time.monotonic() + 5
    while True:
        status, _, body = s.api('upload_status', id=upload_id)
        if status == 200: break
        if status != 409 or time.monotonic() >= deadline:
            raise AssertionError(f'interrupted chunk did not recover: HTTP {status}')
        time.sleep(0.03)
    s.expect('disconnect rolls back unacknowledged bytes', json.loads(body)['offset'] == CHUNK)
    for offset in range(CHUNK, len(content), CHUNK):
        s.json_ok('resume next binary chunk', send_chunk(s, upload_id, offset, content[offset:offset+CHUNK]))
    # Read only response headers and intentionally discard the completion body;
    # restart then reconcile by the persisted receipt instead of uploading again.
    connection = http.client.HTTPConnection('127.0.0.1', service.port, timeout=10)
    connection.request('POST', '/api/upload_complete', json.dumps({'id': upload_id}),
                       {'Authorization': s.authorization, 'Content-Type': 'application/json'})
    response = connection.getresponse()
    s.expect('server committed before completion response was discarded', response.status == 200)
    connection.close()
    service.recreate()
    receipt = get_status(s, upload_id)
    s.expect('lost completion response survives restart as completed receipt',
             receipt['completed'] is True and receipt['path'] == 'resumed.bin')
    again = complete(s, upload_id)
    s.expect('retry is idempotent and preserves content hash', again['path'] == 'resumed.bin'
             and hashlib.sha256((service.data / 'resumed.bin').read_bytes()).digest() == hashlib.sha256(content).digest()
             and len(list(service.data.glob('resumed*'))) == 1)
    acknowledge(s, upload_id)
    service.recreate()
    acknowledged = get_status(s, upload_id)
    s.expect('acknowledgment survives process/container replacement', acknowledged['acknowledged'] is True
             and (service.data / 'resumed.bin').read_bytes() == content)
    for suffix in ('data', 'receipt'):
        status, _, _ = s.api('file', method='GET', file='.gallery-uploads/' + upload_id + '/' + suffix)
        s.expect('completed staging never becomes publicly readable: ' + suffix, status != 200)

    bad = begin(s, 'wrong-fingerprint.txt', b'right')
    s.json_ok('receive bytes with incorrect declared fingerprint', send_chunk(s, bad['id'], 0, b'wrong'))
    status, _, _ = s.api('upload_complete', id=bad['id'])
    s.expect('fingerprint mismatch cannot publish a file', status == 422
             and not (service.data / 'wrong-fingerprint.txt').exists())
    s.json_ok('cancel incorrect transfer and release storage', s.api('upload_cancel', id=bad['id']))
    status, _, _ = s.api('upload_status', id=bad['id'])
    s.expect('cancel removes the private transfer', status == 404)

    scoped = begin(service.scoped, 'scoped.txt', b'user root data')
    service.scoped.json_ok('receive scoped chunk', send_chunk(service.scoped, scoped['id'], 0, b'user root data'))
    complete(service.scoped, scoped['id'])
    acknowledge(service.scoped, scoped['id'])
    s.expect('scoped upload publishes only within its own root',
             (service.data / 'scoped' / 'scoped.txt').read_bytes() == b'user root data'
             and not (service.data / 'scoped.txt').exists())
    oversized = {'filename': 'large.bin', 'size': (1 << 30) + 1,
                 'fingerprint': fingerprint(b''), 'fingerprint_algorithm': ALGORITHM}
    status, _, _ = s.api('upload_init', payload=oversized)
    s.expect('chunking cannot bypass configured 1 GiB file/request limits', status == 413)
    oversized['size'] = (64 << 20) + 1
    status, _, _ = s.api('upload_init', payload=oversized)
    s.expect('declared size reserves the configured resume storage budget', status == 503)
    oversized['size'] = 64 << 20
    reservation = s.json_ok('entire declared budget is available after completed payload cleanup',
                            s.api('upload_init', payload=oversized))
    s.json_ok('release budget-only reservation without uploading its body',
              s.api('upload_cancel', id=reservation['id']))
    # More successful files than the per-account in-flight limit must still work.
    for number in range(9):
        ready = begin(s, f'empty-{number}.txt', b'')
        complete(s, ready['id'])
        acknowledge(s, ready['id'])
    s.expect('completed receipts release active upload slots', True)
    run_record_permission_checks(service)
    run_archive_preview_checks(service)
    run_archive_filename_checks(service)
    run_trash_capacity_checks(service)
    # Account-scoped test helpers also emit independent checks; include them in
    # the final report rather than silently reporting only administrator checks.
    for client in (service.other, service.viewer, service.scoped, service.denied):
        s.checks.extend(client.checks)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--mode', choices=['binary', 'docker'], default='binary')
    parser.add_argument('--binary', default='./bin/gallery')
    parser.add_argument('--image', default='gallery:local')
    parser.add_argument('--port', type=int, default=0)
    parser.add_argument('--report', type=Path)
    args = parser.parse_args()
    started = time.monotonic()
    source_hash = BASE['source_fingerprint']()
    if args.mode == 'docker':
        inspected = json.loads(subprocess.check_output(['docker', 'image', 'inspect', args.image], text=True))[0]
        artifact_hash = inspected['Id']; runtime_platform = inspected['Os'] + '/' + inspected['Architecture']
    else:
        artifact_hash = hashlib.sha256(Path(args.binary).read_bytes()).hexdigest()
        runtime_platform = os.uname().sysname + '/' + os.uname().machine
    with tempfile.TemporaryDirectory(prefix='gallery-lifecycle-') as temporary:
        folder = Path(temporary); folder.chmod(0o755)
        service = Service(args, folder)
        try:
            service.start(); run_checks(service)
            result = {'status': 'passed', 'mode': args.mode, 'checks': service.suite.checks,
                      'skipped_checks': service.skipped_checks,
                      'record_checks_storage': service.record_checks_storage,
                      'check_count': len(service.suite.checks), 'source_sha256': source_hash,
                      'artifact_sha256': artifact_hash, 'runtime_platform': runtime_platform,
                      'duration_seconds': round(time.monotonic()-started, 2),
                      'timestamp_utc': time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime())}
            if args.report:
                args.report.parent.mkdir(parents=True, exist_ok=True)
                args.report.write_text(json.dumps(result, ensure_ascii=False, indent=2) + '\n')
            print(f'PASS {len(service.suite.checks)} lifecycle/resume checks ({args.mode})', flush=True)
        except Exception:
            print(BASE['safe_service_logs'](service.logs()[-16000:], service.suite.private_values))
            raise
        finally:
            service.stop()


if __name__ == '__main__':
    main()
