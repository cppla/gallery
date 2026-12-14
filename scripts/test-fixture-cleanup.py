#!/usr/bin/env python3
"""Check stopped-container fixture cleanup using real Linux ownership boundaries."""
import argparse
import json
from pathlib import Path
import runpy
import subprocess
import tempfile

LIFECYCLE = runpy.run_path(str(Path(__file__).with_name('test-lifecycle.py')))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--image', default='gallery:local')
    parser.add_argument('--report', type=Path)
    args = parser.parse_args()
    checks = []

    def check(label, condition):
        if not condition:
            raise AssertionError(label)
        checks.append(label)
        print('PASS ' + label, flush=True)

    with tempfile.TemporaryDirectory(prefix='gallery-fixture-cleanup-') as temporary:
        service_args = argparse.Namespace(mode='docker', image=args.image, port=0)
        service = LIFECYCLE['Service'](service_args, Path(temporary))
        service.data_volume = service.name + '-data'
        mount = f'type=volume,src={service.data_volume},dst=/data'
        subprocess.run(['docker', 'volume', 'create', service.data_volume],
                       check=True, stdout=subprocess.DEVNULL)

        def probe(user, command):
            return subprocess.run(['docker', 'run', '--rm', '--user', user, '--read-only',
                                   '--network', 'none', '--cap-drop=ALL',
                                   '--security-opt=no-new-privileges', '--mount', mount,
                                   '--entrypoint', 'sh', args.image, '-c', command],
                                  text=True, capture_output=True, timeout=30)

        def exited_service():
            # -check performs real application initialization, including the
            # private cache, and exits before Service.stop is called.
            result = subprocess.run(['docker', 'run', '--name', service.name, '--user',
                                     '10001:10001', '--network', 'none', '--mount', mount,
                                     '--env-file', str(service.envfile), args.image, '-check'],
                                    text=True, capture_output=True, timeout=30)
            service.container = True
            check('fixture service initializes and exits cleanly', result.returncode == 0)

        try:
            # A named volume keeps Linux UID/mode semantics on Docker Desktop
            # too; a macOS bind mount can mask this GitHub runner failure.
            initialized = probe('10001:10001', 'chmod 0777 /data; printf retained > /data/keep.txt')
            check('isolated Linux volume permits both fixture identities', initialized.returncode == 0)
            exited_service()
            private = probe('10001:10001', "stat -c '%u:%g:%a' /data/.cache /data/.cache/gallery")
            check('application cache remains owned by UID10001 with mode0700',
                  private.returncode == 0 and private.stdout.strip() == '10001:10001:700\n10001:10001:700')
            service.stop(crash=True)
            preserved = probe('10001:10001', "stat -c '%a' /data/.cache /data/.cache/gallery")
            check('crash and recreate cleanup preserves private permissions',
                  preserved.returncode == 0 and preserved.stdout.strip() == '700\n700')
            exited_service()
            old_cleanup = subprocess.run(['docker', 'exec', service.name, 'chmod', '-R', 'a+rwX', '/data'],
                                         text=True, capture_output=True, timeout=10)
            check('old exec cleanup cannot run after the service exits', old_cleanup.returncode != 0)
            denied = probe('1000:1000', 'rm -rf /data/.cache')
            check('unprivileged Linux runner cannot remove private cache before cleanup',
                  denied.returncode != 0 and 'Permission denied' in denied.stderr)
            service.stop()
            readable = probe('1000:1000', 'test "$(cat /data/keep.txt)" = retained && rm -rf /data/.cache && test ! -e /data/.cache')
            check('stopped-service cleanup allows UID1000 removal and preserves fixture content', readable.returncode == 0)
            image = json.loads(subprocess.check_output(['docker', 'image', 'inspect', args.image], text=True))[0]
            result = {'status': 'passed', 'check_count': len(checks), 'checks': checks,
                      'runtime_platform': image['Os'] + '/' + image['Architecture'],
                      'fixture_storage': 'isolated Docker volume', 'application_uid': 10001,
                      'cleanup_runner_uid': 1000, 'artifact_sha256': image['Id'],
                      'source_sha256': LIFECYCLE['BASE']['source_fingerprint']()}
            if args.report:
                args.report.parent.mkdir(parents=True, exist_ok=True)
                args.report.write_text(json.dumps(result, indent=2) + '\n')
        finally:
            # These names are generated above and never refer to user data.
            if service.container:
                subprocess.run(['docker', 'rm', '--force', service.name], check=False,
                               stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            subprocess.run(['docker', 'volume', 'rm', service.data_volume], check=True,
                           stdout=subprocess.DEVNULL)


if __name__ == '__main__':
    main()
