#!/usr/bin/env python3
"""Exercise thumbnails behind restrictive CSP using generated local fixtures only."""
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
    parser.add_argument('--report', type=Path, default=Path('test-results/thumbnail-csp.json'))
    parser.add_argument('--exchange-dir', type=Path)
    args = parser.parse_args()
    args.report.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix='gallery-thumbnail-csp-') as temporary:
        folder = Path(temporary)
        folder.chmod(0o755)
        service = LIFECYCLE['Service'](args, folder)
        service.env.update({'GALLERY_CACHE_MAX_BYTES': str(64 << 20), 'GALLERY_LAYOUT': 'grid',
                            'GALLERY_FOLDER_PREVIEW_IMAGE': 'true'})
        service.env.pop('GALLERY_TRASH_MAX_BYTES', None)
        service.envfile.write_text(''.join(f'{key}={value}\n' for key, value in service.env.items()))
        sentinel = secrets.token_hex(32)
        (service.data / 'runtime-fixture-token.txt').write_text(sentinel)
        for directory in ['media', 'media/album', 'faults', 'cancel', 'cancel-scroll', 'empty', 'replacement', 'scoped/media', 'scroll-album', 'virtual-album']:
            (service.data / directory).mkdir()
        image = LIFECYCLE['BASE']['png'](320, 180)
        for i in range(29):
            (service.data / 'scroll-album' / f'photo-{i:02d}.png').write_bytes(image)
        for i in range(201):
            (service.data / 'virtual-album' / f'photo-{i:03d}.png').write_bytes(image)
        for name in ['media/image.png', 'media/album/cover.png', 'faults/retry.png',
                     'faults/denied.png', 'faults/oversized.png', 'cancel/held.png',
                     'cancel-scroll/held.png']:
            (service.data / name).write_bytes(image)
        (service.data / 'media/document.pdf').write_bytes(LIFECYCLE['BASE']['pdf']())
        pixels = service.data / 'pixels'
        (pixels / 'cover').mkdir(parents=True)
        (pixels / 'empty').mkdir()
        (pixels / 'legacy-empty').mkdir()
        single_pixel = LIFECYCLE['BASE']['png'](1, 1)
        (pixels / 'pixel.png').write_bytes(single_pixel)
        (pixels / 'cover' / 'cover.png').write_bytes(single_pixel)
        (pixels / 'image.png').write_bytes(b'invalid PNG fixture')
        (service.data / 'replacement/image.png').write_bytes(LIFECYCLE['BASE']['png'](180, 320))
        (service.data / 'scoped/media/image.png').write_bytes(LIFECYCLE['BASE']['png'](90, 90))
        for i in range(240):
            (service.data / 'cancel-scroll' / f'z-{i:03d}.txt').write_text('scroll fixture\n')
        command = (['docker', 'run', '--rm', '--entrypoint', 'ffmpeg', args.image]
                   if args.mode == 'docker' else ['ffmpeg'])
        command += ['-hide_banner', '-loglevel', 'error', '-f', 'lavfi', '-i',
                    'color=c=blue:s=160x90:d=0.5', '-c:v', 'libx264', '-pix_fmt', 'yuv420p',
                    '-movflags', 'frag_keyframe+empty_moov', '-f', 'mp4', 'pipe:1']
        with (service.data / 'media/video.mp4').open('wb') as video:
            subprocess.run(command, stdout=video, check=True, timeout=60)
        if args.mode == 'docker':
            inspected = json.loads(subprocess.check_output(['docker', 'image', 'inspect', args.image], text=True))[0]
            artifact, platform = inspected['Id'], inspected['Os'] + '/' + inspected['Architecture']
        else:
            artifact = hashlib.sha256(Path(args.binary).read_bytes()).hexdigest()
            platform = os.uname().sysname + '/' + os.uname().machine
        exchange_created = False
        try:
            service.start()
            config = {'base': service.base, 'username': 'admin', 'password': service.password,
                      'scoped_password': service.scoped_password,
                      'sentinel': sentinel, 'runtime': platform, 'artifact_sha256': artifact,
                      'source_sha256': LIFECYCLE['BASE']['source_fingerprint'](),
                      'cache_dir': str(service.data / '.cache' / 'gallery' / 'images'),
                      'container': service.name if args.mode == 'docker' else None}
            if args.exchange_dir:
                args.exchange_dir.mkdir(mode=0o700)
                exchange_created = True
                config['cache_probe'] = False
                client = args.exchange_dir / 'client.json'
                client.touch(mode=0o600)
                client.write_text(json.dumps(config))
                (args.exchange_dir / 'ready').touch(mode=0o600)
                print('Isolated CSP fixture ready; awaiting stop file', flush=True)
                end = time.monotonic() + 900
                while not (args.exchange_dir / 'stop').exists():
                    if time.monotonic() > end:
                        raise TimeoutError('Isolated CSP fixture expired')
                    time.sleep(0.2)
            else:
                subprocess.run(['node', str(Path(__file__).with_suffix('.cjs')), str(args.report)],
                               input=json.dumps(config), text=True, check=True, timeout=240)
        finally:
            service.stop()
            if exchange_created:
                shutil.rmtree(args.exchange_dir)


if __name__ == '__main__':
    main()
