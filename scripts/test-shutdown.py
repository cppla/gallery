#!/usr/bin/env python3
"""Verify SIGTERM drains active transfers using isolated native/Docker fixtures."""
import argparse
import hashlib
import http.client
import json
import os
from pathlib import Path
import runpy
import signal
import subprocess
import tempfile
import time

LIFECYCLE = runpy.run_path(str(Path(__file__).with_name('test-lifecycle.py')))
BLOCK = bytes(range(256)) * 4096


def running(service):
    if service.args.mode == 'binary':
        return service.process.poll() is None
    return subprocess.check_output(
        ['docker', 'inspect', '--format', '{{.State.Running}}', service.name],
        text=True, timeout=5).strip() == 'true'


def terminate(service):
    if service.args.mode == 'binary':
        service.process.send_signal(signal.SIGTERM)
    else:
        subprocess.run(['docker', 'kill', '--signal=TERM', service.name],
                       stdout=subprocess.DEVNULL, check=True, timeout=5)


def wait_for_exit(service):
    if service.args.mode == 'binary':
        code = service.process.wait(timeout=8)
    else:
        code = int(subprocess.check_output(['docker', 'wait', service.name],
                                          text=True, timeout=8).strip())
    assert code == 0, f'unclean exit code: {code}'


def completed_request(service, request_id):
    for line in service.logs().splitlines():
        try:
            event = json.loads(line)
        except ValueError:
            continue
        if event.get('msg') == 'request' and event.get('request_id') == request_id:
            return event
    return None


def check_transfer(args, kind, *, paced=False):
    with tempfile.TemporaryDirectory(prefix='gallery-shutdown-') as temporary:
        folder = Path(temporary)
        folder.chmod(0o755)
        service = LIFECYCLE['Service'](args, folder)
        connection = None
        size = (32 if kind == 'download' else 9) * len(BLOCK)
        expected = hashlib.sha256()
        for _ in range(size // len(BLOCK)):
            expected.update(BLOCK)
        if kind == 'download':
            with (service.data / 'fixture.bin').open('wb') as output:
                for _ in range(size // len(BLOCK)):
                    output.write(BLOCK)
        try:
            service.start()
            connection = http.client.HTTPConnection('127.0.0.1', service.port, timeout=15)
            connection.connect()
            if kind == 'download':
                # Leave TCP receive autotuning intact. Shrinking a connected
                # socket and growing it later can leave a small Linux window
                # clamp and make this a slow-client timeout test instead.
                # The audit assertions below prove this response is still in
                # flight; buffering the entire fixture is a failed precondition.
                connection.request('GET', '/api/download?file=fixture.bin',
                                   headers={'Authorization': service.suite.authorization})
                response = connection.getresponse()
                assert response.status == 200
                assert int(response.getheader('Content-Length')) == size
                request_id = response.getheader('X-Request-ID')
                assert request_id
                digest = hashlib.sha256()
                first = response.read(1024)
                assert len(first) == 1024
                digest.update(first)
                received = len(first)
                assert completed_request(service, request_id) is None, (
                    'download test precondition failed: server already finished before SIGTERM')
            else:
                boundary = 'gallery-shutdown-test'
                prefix = (f'--{boundary}\r\nContent-Disposition: form-data; name="file"; '
                          'filename="saved.bin"\r\nContent-Type: application/octet-stream\r\n\r\n').encode()
                suffix = f'\r\n--{boundary}--\r\n'.encode()
                connection.putrequest('POST', '/api/upload?dir=')
                connection.putheader('Authorization', service.suite.authorization)
                connection.putheader('Content-Type', 'multipart/form-data; boundary=' + boundary)
                connection.putheader('Content-Length', str(len(prefix) + size + len(suffix)))
                connection.endheaders(prefix + BLOCK)
                deadline = time.monotonic() + 5
                while not any(p.stat().st_size > 0 for p in service.data.glob('.gallery-tmp-*')):
                    if time.monotonic() > deadline:
                        raise AssertionError('upload did not enter its body handler')
                    time.sleep(0.02)
            started = time.monotonic()
            terminate(service)
            time.sleep(0.25)
            assert running(service), 'service exited before the active transfer could finish'
            if kind == 'download':
                assert completed_request(service, request_id) is None, (
                    'download test precondition failed: a proxy buffered the entire response')
                while True:
                    data = response.read(1 << 20)
                    if not data:
                        break
                    received += len(data)
                    digest.update(data)
                    if paced and received < size:
                        # Keep the Docker port forwarder busy after the final
                        # server write without changing the TCP window.
                        time.sleep(0.13)
                assert received == size, (received, size)
                assert digest.hexdigest() == expected.hexdigest(), 'download content changed'
            else:
                for _ in range(size // len(BLOCK) - 1):
                    connection.send(BLOCK)
                connection.send(suffix)
                response = connection.getresponse()
                body = json.loads(response.read())
                assert response.status == 200 and body.get('success') is True
                assert body.get('path') == 'saved.bin'
                with (service.data / 'saved.bin').open('rb') as source:
                    digest = hashlib.file_digest(source, 'sha256')
                assert (service.data / 'saved.bin').stat().st_size == size
                assert digest.hexdigest() == expected.hexdigest(), 'saved upload content changed'
            connection.close()
            connection = None
            wait_for_exit(service)
            elapsed = time.monotonic() - started
            assert elapsed < 20, f'transfer needed the entire shutdown deadline: {elapsed}'
            assert not list(service.data.glob('.gallery-tmp-*')), 'upload staging file leaked'
            result = {'transfer': kind, 'bytes': size, 'sha256': expected.hexdigest(),
                      'alive_after_signal': True, 'exit_code': 0,
                      'shutdown_seconds': round(elapsed, 3)}
            if kind == 'download':
                result['paced_reader'] = paced
                event = completed_request(service, request_id)
                assert event and event.get('status') == 200 and event.get('bytes') == size
                result['server_request_pending_before_and_after_signal'] = True
                result['server_completed_bytes'] = event['bytes']
            return result
        except Exception:
            # Preserve the request audit on failure before removing the
            # disposable service and its temporary filesystem.
            print(LIFECYCLE['BASE']['safe_service_logs'](
                service.logs()[-16000:], service.suite.private_values), flush=True)
            raise
        finally:
            if connection:
                connection.close()
            service.stop()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--mode', choices=['binary', 'docker'], default='binary')
    parser.add_argument('--binary', default='bin/gallery')
    parser.add_argument('--image', default='gallery:local')
    parser.add_argument('--port', type=int, default=0)
    parser.add_argument('--report', type=Path)
    args = parser.parse_args()
    if args.mode == 'docker':
        inspected = json.loads(subprocess.check_output(['docker', 'image', 'inspect', args.image], text=True))[0]
        artifact, platform = inspected['Id'], inspected['Os'] + '/' + inspected['Architecture']
    else:
        artifact = hashlib.sha256(Path(args.binary).read_bytes()).hexdigest()
        platform = os.uname().sysname + '/' + os.uname().machine
    checks = [check_transfer(args, kind) for kind in ('download', 'upload')]
    if args.mode == 'docker':
        checks.append(check_transfer(args, 'download', paced=True))
    result = {'status': 'passed', 'check_count': len(checks), 'checks': checks,
              'runtime_platform': platform, 'artifact_sha256': artifact,
              'source_sha256': LIFECYCLE['BASE']['source_fingerprint']()}
    if args.report:
        args.report.parent.mkdir(parents=True, exist_ok=True)
        args.report.write_text(json.dumps(result, indent=2) + '\n')
    print(json.dumps(result))


if __name__ == '__main__':
    main()
