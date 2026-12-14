#!/usr/bin/env python3
"""Check sessions, cache authorization/versioning, aliases and ZIP admission in isolation."""
import argparse
import contextlib
import hashlib
import http.client
import http.cookies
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
import uuid
import zipfile


def check_session_quota(admin, reader, helpers, check):
    """Exercise account admission through HTTP, without filling the global quota."""
    header = helpers['header_value']

    def cookie_from(headers):
        cookies = http.cookies.SimpleCookie()
        cookies.load(header(headers, 'Set-Cookie'))
        value = cookies.get('gallery_session')
        if value is None:
            raise AssertionError('session response has no cookie')
        admin.private_values.append(value.value)
        return 'gallery_session=' + value.value

    def request(path, cookie=None, token=None, body=None):
        headers = {}
        if cookie: headers['Cookie'] = cookie
        if token: headers['X-Gallery-CSRF'] = token
        return admin.request(path, body=body, auth=False, headers=headers)

    status, headers, body = request('/api/session')
    initial = json.loads(body)
    check('quota fixture obtains anonymous CSRF session', status == 200 and not initial['authenticated'])
    anonymous, anonymous_token = cookie_from(headers), initial['csrf_token']
    admin.private_values.append(anonymous_token)

    def login(username, password, cookie=anonymous, token=anonymous_token):
        return request('/api/login', cookie, token, {'username': username, 'password': password})

    def session_from(response):
        status, headers, body = response
        if status != 200:
            raise AssertionError('expected successful fixture login, received ' + str(status))
        payload = json.loads(body)
        token = payload['session_token']
        admin.private_values.append(token)
        return cookie_from(headers), token

    sessions = [session_from(login(reader.username, reader.password)) for _ in range(32)]
    check('one read-only account admits 32 distinct sessions', len({cookie for cookie, _ in sessions}) == 32)
    status, headers, _ = login(reader.username.upper(), reader.password)
    check('33rd account session is limited with retry advice', status == 429 and header(headers, 'Retry-After') == '60')
    administrator = session_from(login(admin.username, admin.password))
    check('another account can still create an administrator session',
        json.loads(request('/api/session', administrator[0])[2]).get('username') == admin.username)
    check('account quota preserves existing reader session',
        json.loads(request('/api/session', sessions[0][0])[2]).get('authenticated') is True)
    check('account quota preserves valid Basic access', reader.request('/api/file?file=source.png')[0] == 200)
    check('quota fixture account remains read-only', reader.api('new_file', items=[helpers['item']('', True)], name='must-not-create.txt')[0] == 403)
    rotated = session_from(login(reader.username, reader.password, *sessions[0]))
    check('same-account re-login rotates its own full-quota slot', rotated[0] != sessions[0][0]
        and json.loads(request('/api/session', sessions[0][0])[2]).get('authenticated') is False)
    sessions[0] = rotated
    status, _, _ = login(reader.username, reader.password, *administrator)
    check('another-account cookie cannot bypass the target quota', status == 429)
    check('rejected account switch preserves administrator session',
        json.loads(request('/api/session', administrator[0])[2]).get('username') == admin.username)
    status, _, body = request('/logout', *sessions[1], body={})
    check('logout releases an account session', status == 200 and json.loads(body).get('success') is True)
    replacement = session_from(login(reader.username, reader.password))
    check('released account slot admits a new session', replacement[0] != sessions[1][0])
    sessions[1] = replacement
    for cookie, token in sessions + [administrator]:
        status, _, _ = request('/logout', cookie, token, {})
        if status != 200:
            raise AssertionError('fixture logout failed: ' + str(status))
    check('all generated cookie sessions are explicitly logged out', True)
    return {'per_account_limit': 32, 'excess_login_status': 429, 'other_account_login_status': 200,
        'global_quota_exhaustion_tested': False}


def check_cache_replacement(admin, reader, helpers, check, data, container):
    """Replace a generated image via upload/unzip, preserving ZIP member mtime."""
    name = 'cache-version.png'
    route = '/api/file?file=' + name
    thumb_route = route + '&resize=320'
    observations = []
    for phase, dimensions in enumerate(((16, 8), (8, 16))):
        source = helpers['png'](*dimensions)
        source += b'\0' * (4096 - len(source))
        archive = io.BytesIO()
        with zipfile.ZipFile(archive, 'w') as output:
            member = zipfile.ZipInfo(name, (2020, 1, 1, 0, 0, 0))
            member.compress_type = zipfile.ZIP_DEFLATED
            output.writestr(member, source)
        archive_name = f'cache-version-{phase}.zip'
        admin.json_ok(f'upload timestamp-preserving image fixture {phase}', admin.upload('', archive_name, archive.getvalue()))
        admin.json_ok(f'extract timestamp-preserving image fixture {phase}', admin.api('unzip', items=[helpers['item'](archive_name)], dir=''))
        if container:
            values = subprocess.check_output(['docker', 'exec', container, 'stat', '-c', '%i %s %Y', '/data/' + name], text=True).split()
            inode, size, modified = map(int, values)
        else:
            info = (data / name).stat()
            inode, size, modified = info.st_ino, info.st_size, int(info.st_mtime)
        conditional = {'If-None-Match': observations[0]['original_etag']} if phase else {}
        status, headers, raw = reader.request(route, headers=conditional)
        original_etag = helpers['header_value'](headers, 'ETag')
        check(f'image version {phase} original returns current bytes', status == 200 and raw == source and bool(original_etag))
        check(f'image version {phase} original omits mtime-only validator', not helpers['header_value'](headers, 'Last-Modified'))
        conditional = {'If-None-Match': observations[0]['thumbnail_etag']} if phase else {}
        status, headers, thumbnail = reader.request(thumb_route, headers=conditional)
        thumbnail_etag = helpers['header_value'](headers, 'ETag')
        check(f'image version {phase} thumbnail returns JPEG', status == 200 and thumbnail.startswith(b'\xff\xd8') and bool(thumbnail_etag))
        check(f'image version {phase} thumbnail omits mtime-only validator', not helpers['header_value'](headers, 'Last-Modified'))
        metadata = reader.json_ok(f'image version {phase} metadata request', reader.api('file_metadata', file=name)).get('image', {})
        check(f'image version {phase} metadata matches current dimensions', (metadata.get('width'), metadata.get('height')) == dimensions)
        check(f'image version {phase} unchanged thumbnail revalidates', reader.request(thumb_route, headers={'If-None-Match': thumbnail_etag})[0] == 304)
        check(f'image version {phase} unchanged original revalidates', reader.request(route, headers={'If-None-Match': original_etag})[0] == 304)
        if phase:
            headers = {'If-Modified-Since': 'Wed, 01 Jan 2020 00:00:00 GMT'}
            status, _, raw_date = reader.request(route, headers=headers)
            check('mtime-only original condition cannot reuse old content', status == 200 and raw_date == source)
            status, _, thumb_date = reader.request(thumb_route, headers=headers)
            check('mtime-only thumbnail condition cannot reuse old content', status == 200 and thumb_date == thumbnail)
        observations.append({'inode': inode, 'size': size, 'mtime_seconds': modified, 'dimensions': list(dimensions),
            'source_sha256': hashlib.sha256(raw).hexdigest(), 'thumbnail_sha256': hashlib.sha256(thumbnail).hexdigest(),
            'original_etag': original_etag, 'thumbnail_etag': thumbnail_etag})
    before, after = observations
    check('replacement fixture changes inode while retaining size and mtime', before['inode'] != after['inode']
        and before['size'] == after['size'] == 4096 and before['mtime_seconds'] == after['mtime_seconds'])
    check('replacement invalidates original and thumbnail validators', before['original_etag'] != after['original_etag']
        and before['thumbnail_etag'] != after['thumbnail_etag'])
    check('replacement returns new thumbnail without manual cache cleanup', before['thumbnail_sha256'] != after['thumbnail_sha256'])
    return observations


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--mode', choices=['binary', 'docker'], default='binary')
    parser.add_argument('--binary', default='./bin/gallery')
    parser.add_argument('--image', default='gallery:local')
    parser.add_argument('--report', type=Path)
    parser.add_argument('--wait-idle', action='store_true', help='also wait for the production ZIP write idle limit')
    args = parser.parse_args()
    helpers = runpy.run_path(str(Path(__file__).resolve().parent / 'test-deployment.py'))
    name = 'gallery-security-' + uuid.uuid4().hex[:12]
    admin_password, reader_password = secrets.token_urlsafe(24), secrets.token_urlsafe(24)
    with socket.socket() as listener:
        listener.bind(('127.0.0.1', 0))
        port = listener.getsockname()[1]
    admin = helpers['Suite'](f'http://127.0.0.1:{port}', 'admin', admin_password)
    reader = helpers['Suite'](admin.base, 'reader', reader_password)
    checks, connections = [], []
    running, process, output, paused = False, None, None, None

    def check(label, condition):
        if not condition:
            raise AssertionError(label)
        checks.append(label)
        print('PASS ' + label, flush=True)

    def docker(*parts, **kwargs):
        return subprocess.check_output(['docker', *parts], **kwargs)

    def close_download(connection):
        response = getattr(connection, '_gallery_response', None)
        if response is not None:
            response.close()
        connection.close()

    with tempfile.TemporaryDirectory(prefix='gallery-security-', dir='/tmp') as temporary:
        folder = Path(temporary)
        folder.chmod(0o755)
        data, state = folder / 'data', folder / 'state'
        data.mkdir(); state.mkdir()
        uid = 33 if os.geteuid() == 0 else os.geteuid()
        gid = 33 if os.geteuid() == 0 else os.getegid()
        if os.geteuid() == 0:
            os.chown(data, uid, gid); os.chown(state, uid, gid)
        data.chmod(0o755); state.chmod(0o700)
        log = folder / 'service.log'
        env = {key: value for key, value in os.environ.items() if not key.startswith('GALLERY_')}
        settings = {
            'GALLERY_ROOT': '/data' if args.mode == 'docker' else str(data),
            'GALLERY_STATE_DIR': '/state' if args.mode == 'docker' else str(state),
            'GALLERY_LISTEN': ':8080' if args.mode == 'docker' else f'127.0.0.1:{port}',
            'GALLERY_USERNAME': 'admin', 'GALLERY_PASSWORD': admin_password,
            'GALLERY_ALLOW_ALL': 'true', 'GALLERY_ALLOW_SETTINGS': 'false',
            'GALLERY_UPLOAD_MAX_FILESIZE': '1073741824', 'GALLERY_MAX_REQUEST_BYTES': '1073741824',
            'GALLERY_USERS': json.dumps({'reader': {'password': reader_password,
                'allow_download': True, 'allow_mass_download': True,
                'files_exclude': '^secret[.]txt$', 'dirs_exclude': '^private(?:/|$)'}}),
        }
        env.update(settings)

        def chmod_source(mode):
            if args.mode == 'docker':
                docker('exec', name, 'chmod', f'{mode:o}', '/data/source.png')
            else:
                (data / 'source.png').chmod(mode)

        def archive_sizes():
            if args.mode == 'docker':
                text = docker('exec', name, 'sh', '-c',
                    'for f in /state/gallery-download-*.zip; do [ ! -f "$f" ] || stat -c %s "$f" 2>/dev/null || true; done',
                    text=True)
                return [int(line) for line in text.splitlines()]
            sizes = []
            for path in state.glob('gallery-download-*.zip'):
                with contextlib.suppress(FileNotFoundError): sizes.append(path.stat().st_size)
            return sizes

        def wait_clean(timeout):
            deadline = time.monotonic() + timeout
            while archive_sizes():
                if time.monotonic() >= deadline:
                    raise AssertionError('ZIP temporary files were not reclaimed before the deadline')
                time.sleep(0.2 if timeout < 10 else 1)

        try:
            if args.mode == 'docker':
                command = ['docker', 'run', '--detach', '--name', name, '--user', '33:33',
                    '--read-only', '--cap-drop=ALL', '--security-opt=no-new-privileges',
                    '--tmpfs', '/data:rw,nosuid,nodev,size=96m,mode=1777',
                    '--tmpfs', '/state:rw,nosuid,nodev,size=160m,mode=1777',
                    '--tmpfs', '/tmp:rw,exec,nosuid,nodev,size=16m,mode=1777',
                    '--publish', f'127.0.0.1:{port}:8080']
                for key in settings:
                    command += ['--env', key]
                subprocess.run(command + [args.image], env=env, check=True, stdout=subprocess.DEVNULL)
                running = True
                artifact = docker('image', 'inspect', args.image, '--format', '{{.Id}}', text=True).strip()
                check('Docker test service runs as UID 33', docker('exec', name, 'id', '-u', text=True).strip() == '33')
            else:
                binary = folder / 'gallery'
                shutil.copyfile(Path(args.binary).resolve(), binary); binary.chmod(0o755)
                artifact = hashlib.sha256(binary.read_bytes()).hexdigest()
                def drop_privileges():
                    os.setgroups([]); os.setgid(gid); os.setuid(uid)
                output = log.open('wb')
                process = subprocess.Popen([str(binary)], env=env, stdout=output, stderr=subprocess.STDOUT,
                    preexec_fn=drop_privileges if os.geteuid() == 0 else None)
                check('native test service uses a non-root identity', uid != 0)
            deadline = time.monotonic() + 30
            while True:
                try:
                    if admin.request('/healthz', auth=False)[0] == 200:
                        break
                except OSError:
                    pass
                if time.monotonic() >= deadline:
                    raise AssertionError('isolated service failed to start')
                time.sleep(0.1)

            admin.json_ok('create image fixture', admin.upload('', 'source.png', helpers['png'](32, 24)))
            if args.mode == 'binary':
                check('uploaded fixture is owned by the non-root service identity', (data / 'source.png').stat().st_uid == uid)
            route = '/api/file?file=source.png&resize=320'
            status, headers, thumbnail = reader.request(route)
            check('read-only user generates initial thumbnail', status == 200 and thumbnail.startswith(b'\xff\xd8'))
            metadata = reader.json_ok('generate initial image metadata', reader.api('file_metadata', file='source.png'))
            check('initial metadata contains decoded dimensions', bool(metadata.get('image')))
            etag = helpers['header_value'](headers, 'ETag')
            chmod_source(0)
            try:
                check('revoked original is unreadable', reader.request('/api/file?file=source.png')[0] == 403)
                for method, conditional in [('GET', {}), ('GET', {'If-None-Match': etag}), ('HEAD', {}), ('GET', {'Range': 'bytes=0-15'})]:
                    code, _, body = reader.request(route, method=method, headers=conditional)
                    check('revoked cached thumbnail rejects ' + method + ' ' + (next(iter(conditional), 'plain')),
                        code == 403 and body != thumbnail)
                code, _, body = reader.api('file_metadata', file='source.png')
                check('revoked metadata omits cached image information', code == 200 and 'image' not in json.loads(body))
            finally:
                chmod_source(0o644)
            code, restored_headers, restored = reader.request(route)
            check('restoring source permission restores thumbnail access', code == 200 and restored == thumbnail)
            restored_etag = helpers['header_value'](restored_headers, 'ETag')
            check('authorized conditional cache response still works', bool(restored_etag) and reader.request(route, headers={'If-None-Match': restored_etag})[0] == 304)

            session_results = check_session_quota(admin, reader, helpers, check)
            cache_results = check_cache_replacement(admin, reader, helpers, check, data, name if args.mode == 'docker' else None)

            admin.json_ok('create filtered file fixture', admin.upload('', 'secret.txt', b'case-filter-sentinel'))
            admin.json_ok('create filtered directory', admin.api('new_folder', items=[helpers['item']('', True)], name='private'))
            admin.json_ok('create filtered descendant', admin.upload('private', 'value.txt', b'case-filter-sentinel'))
            if args.mode == 'docker':
                case_alias = subprocess.run(['docker', 'exec', name, 'test', '-e', '/data/SECRET.TXT']).returncode == 0
            else:
                case_alias = (data / 'SECRET.TXT').exists()
            for path in ['secret.txt', 'SECRET.TXT', 'private/value.txt', 'PRIVATE/value.txt']:
                status, _, body = reader.request('/api/file?file=' + path)
                check('filter or filesystem rejects ' + path, status >= 400 and b'case-filter-sentinel' not in body)

            admin.json_ok('create archive fixture directory', admin.api('new_folder', items=[helpers['item']('', True)], name='zip-fixture'))
            admin.json_ok('create 8 MiB archive source', admin.upload('zip-fixture', 'random.bin', os.urandom(8 << 20)))
            started = time.monotonic()
            if args.mode == 'docker':
                architecture = docker('image', 'inspect', args.image, '--format', '{{.Architecture}}', text=True).strip()
                helper = folder / 'hold-downloads'
                build_env = dict(os.environ, CGO_ENABLED='0', GOOS='linux', GOARCH=architecture)
                subprocess.run(['go', 'build', '-trimpath', '-o', str(helper),
                    str(Path(__file__).resolve().parent / 'testdata/hold-downloads/main.go')], env=build_env, check=True)
                subprocess.run(['docker', 'exec', '-i', name, 'sh', '-c',
                    'cat > /tmp/hold-downloads && chmod 0755 /tmp/hold-downloads'],
                    input=helper.read_bytes(), check=True, stdout=subprocess.DEVNULL)
                started = time.monotonic()
                paused = subprocess.Popen(['docker', 'exec', '-i', name, '/tmp/hold-downloads'],
                    stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
                paused.stdin.write(json.dumps({'Authorization': reader.authorization}) + '\n'); paused.stdin.flush()
                line = paused.stdout.readline()
                if not line:
                    raise RuntimeError('container loopback client did not start: ' + paused.stderr.read())
                try:
                    admitted = json.loads(line)
                except ValueError as error:
                    raise RuntimeError('invalid container loopback client reply: ' + line[:250]) from error
                check('four container-loopback ZIP downloads return 200', admitted.get('admitted') == 4)
            else:
                for _ in range(4):
                    connection = http.client.HTTPConnection('127.0.0.1', port, timeout=10)
                    connection.connect()
                    connections.append(connection)
                    connection.sock.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 1024)
                    connection.request('GET', '/api/download_dir_zip?dir=zip-fixture', headers={'Authorization': reader.authorization})
                    response = connection.getresponse()
                    check('admitted ZIP download returns 200', response.status == 200)
                    connection._gallery_response = response
            sizes = archive_sizes()
            check('four slow downloads retain exactly four bounded archives', len(sizes) == 4 and (32 << 20) <= sum(sizes) < (36 << 20))
            code, headers, _ = reader.request('/api/download_dir_zip?dir=zip-fixture')
            check('fifth archive is rejected with retry advice', code == 503 and helpers['header_value'](headers, 'Retry-After') == '1')
            check('health remains available while ZIP slots are occupied', admin.request('/healthz', auth=False)[0] == 200)
            if args.wait_idle:
                if paused:
                    paused.stdin.write(json.dumps('keep-first') + '\n'); paused.stdin.flush()
                    check('container clients close all but one paused response', json.loads(paused.stdout.readline()).get('closed_others') is True)
                for connection in connections[1:]:
                    close_download(connection)
                wait_clean(75)
                idle_seconds = round(time.monotonic() - started, 3)
                check('production ZIP idle deadline reclaims the remaining archive', 55 <= idle_seconds <= 75)
            else:
                idle_seconds = None
            for connection in connections:
                close_download(connection)
            if paused:
                paused.stdin.write(json.dumps('close') + '\n'); paused.stdin.flush()
                paused.wait(timeout=10)
                paused.stdin.close(); paused.stdout.close(); paused.stderr.close(); paused = None
            wait_clean(5)
            check('disconnect releases every temporary archive', not archive_sizes())
            code, _, prefix = reader.request('/api/download_dir_zip?dir=zip-fixture', headers={'Range': 'bytes=0-15'})
            check('released ZIP slot supports a new range download', code == 206 and prefix.startswith(b'PK'))
            wait_clean(5)
            result = {'status': 'passed', 'mode': args.mode, 'check_count': len(checks) + len(admin.checks) + len(reader.checks),
                'checks': checks + admin.checks + reader.checks, 'source_sha256': helpers['source_fingerprint'](),
                'artifact_sha256': artifact, 'platform': os.uname().sysname + '/' + os.uname().machine,
                'service_uid': 33 if args.mode == 'docker' else uid, 'fixture_case_insensitive': case_alias,
                'archive_source_bytes': 8 << 20, 'maximum_observed_temporary_archives': len(sizes),
                'maximum_observed_temporary_bytes': sum(sizes), 'zip_idle_seconds': idle_seconds,
                'session_quota': session_results, 'cache_replacement': cache_results,
                'disk_exhaustion_tested': False, 'timestamp_utc': time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime())}
            if args.report:
                args.report.parent.mkdir(parents=True, exist_ok=True)
                args.report.write_text(json.dumps(result, ensure_ascii=False, indent=2) + '\n')
            print(f'PASS security regressions: {result["check_count"]} checks', flush=True)
        except Exception:
            diagnostics = docker('logs', '--tail', '30', name, stderr=subprocess.STDOUT, text=True) if running else log.read_text(errors='replace') if log.exists() else ''
            print(helpers['safe_service_logs'](diagnostics, admin.private_values + reader.private_values))
            raise
        finally:
            if paused:
                with contextlib.suppress(OSError): paused.stdin.close()
                try: paused.wait(timeout=10)
                except subprocess.TimeoutExpired: paused.kill(); paused.wait()
                paused.stdout.close(); paused.stderr.close()
            for connection in connections:
                with contextlib.suppress(OSError): close_download(connection)
            if process:
                process.terminate()
                try: process.wait(timeout=10)
                except subprocess.TimeoutExpired: process.kill(); process.wait()
            if output: output.close()
            if running:
                subprocess.run(['docker', 'rm', '--force', name], check=False, stdout=subprocess.DEVNULL)


if __name__ == '__main__':
    main()
