#!/usr/bin/env python3
"""Cross-feature file integrity checks on a disposable native/Docker service."""
import argparse
import binascii
import hashlib
import io
import json
import os
from pathlib import Path
import runpy
import subprocess
import struct
import tempfile
import time
import urllib.parse
import uuid
import zipfile
import zlib

LIFECYCLE = runpy.run_path(str(Path(__file__).with_name('test-lifecycle.py')))
BASE, Service, item = LIFECYCLE['BASE'], LIFECYCLE['Service'], LIFECYCLE['item']


def upload(s, directory, name, content):
    # Quoted filenames must be escaped in MIME, not rewritten on disk.
    boundary = 'gallery-consistency-' + uuid.uuid4().hex
    quoted = name.replace('\\', '\\\\').replace('"', '\\"')
    body = (f'--{boundary}\r\nContent-Disposition: form-data; name="file"; '
            f'filename="{quoted}"\r\nContent-Type: application/octet-stream\r\n\r\n').encode()
    body += content + f'\r\n--{boundary}--\r\n'.encode()
    return s.json_ok('upload exact filename ' + name, s.request(
        '/api/upload?' + urllib.parse.urlencode({'dir': directory}), body, 'POST',
        headers={'Content-Type': 'multipart/form-data; boundary=' + boundary}))


def visible(s, directory):
    old = s.json_ok('complete listing ' + directory, s.api('files', dir=directory))
    status, _, body = s.api('files_stream', dir=directory)
    frames = [json.loads(line) for line in body.splitlines()]
    s.expect('stream completes ' + directory, status == 200 and frames[-1]['type'] == 'done')
    entries = {f['basename'] for frame in frames if frame['type'] == 'files' for f in frame['files']}
    s.expect('both listing APIs agree ' + directory, set(old['files']) == entries)
    return entries, old, frames


def exact(s, filename, content):
    status, _, body = s.api('download', method='GET', file=filename)
    s.expect('download preserves bytes ' + filename, status == 200 and body == content)


def sample_png(bits, color_type, channels):
    def chunk(kind, data):
        return struct.pack('!I', len(data)) + kind + data + struct.pack('!I', binascii.crc32(kind + data) & 0xffffffff)
    header = struct.pack('!2I5B', 2, 1, bits, color_type, 0, 0, 0)
    row = b'\0' + bytes((2 * bits * channels + 7) // 8)
    return b'\x89PNG\r\n\x1a\n' + chunk(b'IHDR', header) + chunk(b'IDAT', zlib.compress(row)) + chunk(b'IEND', b'')


def run_checks(service):
    s = service.suite
    for directory in ('source', 'copied', 'moved', 'restored', 'preview-documents', 'preview-album.png'):
        s.json_ok('create directory ' + directory,
                  s.api('new_folder', items=[item('', True)], name=directory))
    names = ('preview-report.txt', 'report#1.txt', 'a..b.txt', '100%.txt',
             '中文 资料.txt', 'quote"file.txt', "single'quote.txt", 'semi;colon.txt',
             'trailing.', ' leading and trailing ', 'file:stream.txt')
    expected = {name: b'roundtrip\x00\xff:' + name.encode() for name in names}
    for name, content in expected.items():
        result = upload(s, 'source', name, content)
        s.expect('upload returns exact path ' + name, result['path'] == 'source/' + name)
    upload(s, 'source', 'preview-preview-report.txt.png', LIFECYCLE['png'](2, 1))
    entries, listing, frames = visible(s, 'source')
    s.expect('all ordinary names are visible', entries == set(names))
    preview = '/source/preview-preview-report.txt.png'
    s.expect('custom image is used as cover',
             listing['files']['preview-report.txt'].get('custom_preview') == preview
             and any(frame.get('previews', {}).get('preview-report.txt') == preview for frame in frames))
    root_entries, _, _ = visible(s, '')
    s.expect('preview-prefixed directories remain visible',
             {'preview-documents', 'preview-album.png'} <= root_entries)
    for name, content in expected.items():
        source = 'source/' + name
        exact(s, source, content)
        s.json_ok('copy exact filename ' + name, s.api('copy', items=[item(source)], dir='copied'))
        exact(s, 'copied/' + name, content)
        s.json_ok('move exact filename ' + name,
                  s.api('move', items=[item('copied/' + name)], dir='moved'))
        exact(s, 'moved/' + name, content)
        s.json_ok('recycle exact filename ' + name,
                  s.api('delete', items=[item('moved/' + name)]))
        records = s.json_ok('find recycled file ' + name, s.api('trash_list'))['items']
        record = next(entry for entry in records if entry['path'] == 'moved/' + name)
        s.json_ok('restore exact filename ' + name, s.api('trash_restore', id=record['id']))
        exact(s, 'moved/' + name, content)
    moved, _, _ = visible(s, 'moved')
    s.expect('all restored filenames remain visible', moved == set(names))
    result = s.json_ok('archive all filename variants',
                       s.api('zip', items=[item('moved', True)], name='roundtrip.zip'))
    status, _, body = s.api('download', method='GET', file=result['path'])
    s.expect('download archive', status == 200)
    with zipfile.ZipFile(io.BytesIO(body)) as archive:
        archived = {entry.filename: archive.read(entry) for entry in archive.infolist() if not entry.is_dir()}
    s.expect('ZIP retains names and exact bytes', archived == {'moved/' + n: b for n, b in expected.items()})
    s.json_ok('extract archive', s.api('unzip', items=[item(result['path'])], dir='restored'))
    for name, content in expected.items():
        exact(s, 'restored/moved/' + name, content)

    for name in ('app.js', 'app.css', 'logo.png', 'favicon.ico', 'index.html', 'healthz', 'logout'):
        content = b'user file, not an application resource: ' + name.encode()
        uploaded = upload(s, '', name, content)
        listing = s.json_ok('list colliding filename ' + name, s.api('files', dir=''))
        downloadable = s.json_ok('enumerate colliding filename ' + name,
                                 s.api('get_downloadables', items=[item(name)]))
        for origin, route in (('upload', uploaded['url']),
                              ('listing', listing['files'][name]['url_path']),
                              ('downloadables', downloadable[0]['url_path'])):
            status, _, body = s.request(route)
            s.expect(f'{origin} URL resolves to exact user data {name}', status == 200 and body == content)
    for directory, filename in (('api', 'session'), ('_gallery_custom', 'note.txt')):
        s.json_ok('create reserved-route fixture directory ' + directory,
                  s.api('new_folder', items=[item('', True)], name=directory))
        content = b'file beneath route-like directory'
        uploaded = upload(s, directory, filename, content)
        status, _, body = s.request(uploaded['url'])
        s.expect('nested upload URL returns user data ' + directory, status == 200 and body == content)

    # Text API must not decode or silently replace bytes. Browser normalization
    # and no-edit save behavior are covered separately by test-editor-save.cjs.
    texts = {'utf8.txt': '中文资料\n'.encode(), 'bom.txt': b'\xef\xbb\xbfhello\n',
             'crlf.txt': b'one\r\ntwo\r\n', 'cr.txt': b'one\rtwo\r',
             'mixed.txt': b'one\r\ntwo\nthree\r', 'gbk.txt': '中文资料\n'.encode('gbk'),
             'invalid.txt': b'bad\xff\xfe\n', 'empty.txt': b''}
    for name, content in texts.items():
        upload(s, '', name, content)
        status, _, body = s.api('load_text_file', file=name)
        if name in ('gbk.txt', 'invalid.txt'):
            s.expect('unsupported text encoding is rejected ' + name, status == 422)
            status, _, _ = s.api('text_edit', items=[item(name)], text='unintended replacement')
            s.expect('direct save cannot overwrite unsupported source ' + name, status >= 400)
        else:
            s.expect('text read retains exact bytes ' + name, status == 200 and body == content)
            s.json_ok('save valid UTF-8 without byte changes ' + name,
                      s.api('text_edit', items=[item(name)], text=content.decode('utf-8')))
        exact(s, name, content)
    status, _, _ = service.viewer.api('text_edit', items=[item('utf8.txt')], text='denied')
    s.expect('read-only account cannot edit text', status == 403)
    exact(s, 'utf8.txt', texts['utf8.txt'])
    for bits, color_type, channels in ((1, 0, 1), (16, 0, 1), (8, 2, 3), (8, 4, 2), (16, 6, 4)):
        name = f'color-{bits}-{color_type}.png'
        upload(s, '', name, sample_png(bits, color_type, channels))
        metadata = s.json_ok('read image characteristics ' + name, s.api('file_metadata', file=name))
        image = metadata['image']
        s.expect('metadata reflects encoded depth and channels ' + name,
                 image.get('bits') == bits and image.get('channels') == channels)
    status, _, _ = s.api('new_file', items=[item('', True)], name='../escape.txt')
    s.expect('traversal remains rejected', status >= 400 and not (service.folder / 'escape.txt').exists())
    boundary = b'gallery-invalid-filename'
    malformed = (b'--' + boundary + b'\r\nContent-Disposition: form-data; name="file"; '
                 b'filename="invalid-\xff.txt"\r\n\r\nfixture\r\n--' + boundary + b'--\r\n')
    status, _, _ = s.request('/api/upload', malformed, 'POST',
                            headers={'Content-Type': 'multipart/form-data; boundary=' + boundary.decode()})
    s.expect('invalid UTF-8 multipart filename is rejected', status >= 400)
    status, _, _ = s.upload('', 'line-name.txt', b'fixture', relative='bad\nfolder/line-name.txt')
    s.expect('folder upload cannot create newline path components', status >= 400
             and not (service.data / 'bad\nfolder').exists())
    buffer = io.BytesIO()
    with zipfile.ZipFile(buffer, 'w') as archive:
        archive.writestr('invalid-x.txt', b'fixture')
    raw_zip = buffer.getvalue().replace(b'invalid-x.txt', b'invalid-\xff.txt')
    upload(s, '', 'invalid-filename.zip', raw_zip)
    status, _, _ = s.api('unzip', items=[item('invalid-filename.zip')], dir='restored')
    s.expect('invalid UTF-8 ZIP filename is rejected', status >= 400)
    status, _, _ = s.api('upload_init', filename='oversized.bin', size=(1 << 30) + 1,
                        fingerprint=LIFECYCLE['fingerprint'](b''),
                        fingerprint_algorithm=LIFECYCLE['ALGORITHM'])
    s.expect('configured 1 GiB upload limit remains enforced', status == 413)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--mode', choices=['binary', 'docker'], default='binary')
    parser.add_argument('--binary', default='./bin/gallery')
    parser.add_argument('--image', default='gallery:local')
    parser.add_argument('--port', type=int, default=0)
    parser.add_argument('--report', type=Path)
    args = parser.parse_args()
    started = time.monotonic()
    source = BASE['source_fingerprint']()
    if args.mode == 'docker':
        metadata = json.loads(subprocess.check_output(['docker', 'image', 'inspect', args.image], text=True))[0]
        artifact, platform = metadata['Id'], metadata['Os'] + '/' + metadata['Architecture']
    else:
        artifact = hashlib.sha256(Path(args.binary).read_bytes()).hexdigest()
        platform = os.uname().sysname + '/' + os.uname().machine
    with tempfile.TemporaryDirectory(prefix='gallery-consistency-') as temporary:
        folder = Path(temporary); folder.chmod(0o755)
        service = Service(args, folder)
        result = {'status': 'failed', 'mode': args.mode, 'source_sha256': source,
                  'artifact_sha256': artifact, 'runtime_platform': platform}
        try:
            service.start(); run_checks(service)
            result['status'] = 'passed'
        except Exception:
            print(BASE['safe_service_logs'](service.logs()[-16000:], service.suite.private_values))
            raise
        finally:
            service.stop()
            result.update(checks=service.suite.checks, check_count=len(service.suite.checks),
                          duration_seconds=round(time.monotonic()-started, 2),
                          timestamp_utc=time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime()))
            if args.report:
                args.report.parent.mkdir(parents=True, exist_ok=True)
                args.report.write_text(json.dumps(result, ensure_ascii=False, indent=2) + '\n')
        print(f'PASS {len(service.suite.checks)} cross-feature consistency checks ({args.mode})')


if __name__ == '__main__':
    main()
