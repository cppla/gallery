#!/usr/bin/env python3
"""Run acknowledgment browser checks against a generated native/Docker fixture.

--exchange-dir prepares a native fixture for a browser on another machine via
an SSH loopback tunnel. The caller copies client.json privately, adjusts only
its base port for the tunnel, runs the .cjs client, then creates a stop file.
The exchange directory must not already exist; it is removed on exit.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import runpy
import secrets
import shutil
import subprocess
import tempfile
import time

LIFECYCLE = runpy.run_path(str(Path(__file__).with_name('test-lifecycle.py')))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--mode', choices=['binary', 'docker'], default='binary')
    parser.add_argument('--binary', default='bin/gallery')
    parser.add_argument('--image', default='gallery:local')
    parser.add_argument('--port', type=int, default=0)
    parser.add_argument('--report', type=Path)
    parser.add_argument('--exchange-dir', type=Path)
    parser.add_argument('--suite', choices=['ack', 'editor'], default='ack')
    args = parser.parse_args()
    exchange = args.exchange_dir
    if exchange:
        exchange.mkdir(mode=0o700)
    try:
        with tempfile.TemporaryDirectory(prefix='gallery-ack-runtime-') as temporary:
            folder = Path(temporary)
            folder.chmod(0o755)
            service = LIFECYCLE['Service'](args, folder)
            sentinel = secrets.token_hex(32)
            (service.data / 'runtime-fixture-token.txt').write_text(sentinel)
            if args.mode == 'docker':
                inspected = json.loads(subprocess.check_output(['docker', 'image', 'inspect', args.image], text=True))[0]
                artifact = inspected['Id']
                platform = inspected['Os'] + '/' + inspected['Architecture']
            else:
                artifact = hashlib.sha256(Path(args.binary).read_bytes()).hexdigest()
                platform = os.uname().sysname + '/' + os.uname().machine
            try:
                service.start()
                config = {'base': service.base, 'username': 'admin', 'password': service.password,
                          'sentinel': sentinel, 'runtime': platform,
                          'artifact_sha256': artifact,
                          'source_sha256': LIFECYCLE['BASE']['source_fingerprint']()}
                if exchange:
                    client = exchange / 'client.json'
                    client.touch(mode=0o600)
                    client.write_text(json.dumps(config))
                    (exchange / 'ready').touch(mode=0o600)
                    print('Isolated browser fixture ready; awaiting stop file', flush=True)
                    deadline = time.monotonic() + 900
                    while not (exchange / 'stop').exists():
                        if time.monotonic() >= deadline:
                            raise TimeoutError('Isolated browser fixture expired')
                        time.sleep(0.2)
                else:
                    command = (['node', str(Path(__file__).with_name('test-editor-save.cjs')), '--stdin']
                               if args.suite == 'editor' else
                               ['node', str(Path(__file__).with_suffix('.cjs'))])
                    if args.report:
                        args.report.parent.mkdir(parents=True, exist_ok=True)
                        if args.suite == 'editor':
                            command.append('--report')
                        command.append(str(args.report))
                    subprocess.run(command, input=json.dumps(config), text=True, check=True, timeout=210)
            finally:
                service.stop()
    finally:
        if exchange:
            shutil.rmtree(exchange)


if __name__ == '__main__':
    main()
