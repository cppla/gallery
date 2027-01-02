#!/usr/bin/env python3
"""Run a real Gallery download against TCP-only and µTP-only loopback seeds.

Requires python3-libtorrent and a native Gallery binary. Can also run inside
the Gallery image with --network none, using /usr/local/bin/gallery.
"""

import argparse
import base64
import contextlib
import hashlib
import http.cookiejar
import http.server
import json
import os
from pathlib import Path
import secrets
import signal
import socket
import struct
import subprocess
import sys
import tempfile
import threading
import time
import urllib.parse
import urllib.request

import libtorrent as lt


def wait(check, description, timeout=90):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        result = check()
        if result:
            return result
        time.sleep(0.15)
    raise AssertionError("timed out waiting for " + description)


@contextlib.contextmanager
def gallery(binary, config_file, password):
    config = json.loads(config_file.read_text())
    url = 'http://' + config['listen']
    env = {k: v for k, v in os.environ.items() if not k.startswith('GALLERY_')}
    # Use the same Python installation for the worker as for this seeder.
    env['PATH'] = str(Path(sys.executable).parent) + os.pathsep + env['PATH']
    client = urllib.request.build_opener(urllib.request.ProxyHandler({}),
                                         urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
    with subprocess.Popen([binary, '-config', config_file], env=env, stdout=subprocess.DEVNULL,
                          stderr=subprocess.DEVNULL) as process:
        try:
            def ready():
                if process.poll() is not None:
                    raise AssertionError("Gallery exited during startup")
                try:
                    with client.open(url + '/healthz', timeout=2) as response:
                        return response.status == 200
                except OSError:
                    return False

            wait(ready, 'Gallery startup', 15)
            token = ''

            def api(action, body=None):
                request = urllib.request.Request(url + '/api/' + action,
                                                 data=None if body is None else json.dumps(body).encode(),
                                                 headers={'Content-Type': 'application/json', 'X-Gallery-CSRF': token})
                with client.open(request, timeout=10) as response:
                    return json.load(response)

            token = api('session')['csrf_token']
            token = api('login', {'username': config['username'], 'password': password})['session_token']
            yield api
        finally:
            process.terminate()
            try:
                process.wait(15)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()
                raise AssertionError("Gallery did not stop its worker during shutdown")


@contextlib.contextmanager
def local_seed(folder, torrent, mode, partial=False):
    settings = {'listen_interfaces': '127.0.0.1:0', 'outgoing_interfaces': '127.0.0.1',
                'enable_lsd': False, 'enable_dht': False, 'enable_upnp': False, 'enable_natpmp': False,
                'enable_incoming_utp': mode == 'utp', 'enable_outgoing_utp': mode == 'utp',
                'enable_incoming_tcp': mode == 'tcp', 'enable_outgoing_tcp': mode == 'tcp',
                'alert_mask': int(lt.alert.category_t.connect_notification)}
    if partial:
        settings['close_redundant_connections'] = False
    session = lt.session(settings)
    params = lt.add_torrent_params()
    params.ti, params.save_path = torrent, str(folder)
    # Auto-managed seeds can report is_seeding while still paused, rejecting
    # the first µTP handshake before Gallery can request the metadata.
    params.flags &= ~(lt.torrent_flags.auto_managed | lt.torrent_flags.paused)
    if not partial:
        params.flags |= lt.torrent_flags.seed_mode
    handle = session.add_torrent(params)
    def ready():
        status = handle.status()
        has_data = status.num_pieces == torrent.num_pieces() - 1 if partial else status.is_seeding
        return has_data and not status.paused and session.listen_port()

    wait(ready, 'active peer with the expected pieces', 15)
    handle.set_upload_limit(1024 * 1024)

    tracker_password = secrets.token_hex(12)
    auth = 'Basic ' + base64.b64encode(f'fixture:{tracker_password}'.encode()).decode()
    peer = socket.inet_aton('127.0.0.1') + struct.pack('!H', session.listen_port())

    class Tracker(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            if urllib.parse.urlsplit(self.path).path != '/announce' or self.headers.get('Authorization') != auth:
                self.send_error(404)
                return
            body = lt.bencode({'interval': 10, 'peers': peer})
            self.send_response(200)
            self.send_header('Content-Length', str(len(body)))
            # A terminating worker may close the stopped-announce socket early.
            with contextlib.suppress(BrokenPipeError, ConnectionResetError):
                self.end_headers()
                self.wfile.write(body)

        def log_message(self, *args):
            pass

    with http.server.ThreadingHTTPServer(('127.0.0.1', 0), Tracker) as tracker:
        thread = threading.Thread(target=tracker.serve_forever, daemon=True)
        thread.start()
        try:
            tracker_url = f'http://fixture:{tracker_password}@127.0.0.1:{tracker.server_port}/announce'
            magnet = 'magnet:?' + urllib.parse.urlencode({'xt': 'urn:btih:' + str(torrent.info_hashes().v1),
                                                           'tr': tracker_url})
            yield magnet, session, handle
        finally:
            tracker.shutdown()
            thread.join()
            session.pause()


def check_legacy_resume(aria2, binary, cfg, password, seed, data, torrent, source):
    # Build a real, interrupted aria2 download as it would exist in an older Gallery volume.
    task_id = secrets.token_hex(32)
    info_hash = str(torrent.info_hashes().v1)
    store = data / '.gallery-magnets'
    stage = store / task_id
    stage.mkdir(mode=0o700)
    with local_seed(seed, torrent, 'tcp') as (magnet, _, handle):
        args = [aria2, '--no-conf', '--no-netrc=true', '--input-file=-', '--dir=' + str(stage),
                '--enable-dht=false', '--enable-dht6=false', '--bt-enable-lpd=false', '--enable-peer-exchange=false',
                '--interface=127.0.0.1', '--disable-ipv6=true', '--no-proxy=127.0.0.1', '--file-allocation=none',
                '--summary-interval=0', '--max-download-limit=512K', '--seed-time=0']
        with subprocess.Popen(args, stdin=subprocess.PIPE, stdout=subprocess.DEVNULL,
                              stderr=subprocess.DEVNULL) as old:
            try:
                old.stdin.write((magnet + '\n').encode())
                old.stdin.close()
                def partial():
                    if old.poll() is not None:
                        raise AssertionError(f'aria2 exited before the test interruption ({old.returncode})')
                    return handle.status().total_payload_upload >= source.stat().st_size // 3

                wait(partial, 'old aria2 to receive part of the test file')
            finally:
                if old.poll() is None:
                    old.send_signal(signal.SIGINT)
                    try:
                        old.wait(timeout=8)
                    except subprocess.TimeoutExpired:
                        old.kill()
                        old.wait()
                        raise AssertionError('aria2 did not flush its checkpoint on interruption')
    control = (stage / (source.name + '.aria2')).read_bytes()
    assert control[:2] == b'\0\1' and control[10:30].hex() == info_hash, 'old checkpoint missing'

    with local_seed(seed, torrent, 'utp') as (magnet, session, handle):
        album = data / 'legacy'
        album.mkdir()
        catalog = store / 'queue.json'
        jobs = json.loads(catalog.read_text())
        jobs.append({'id': task_id, 'name': source.name, 'dir': album.name, 'status': 'downloading',
                     'owner': 'fixture', 'library': str(data.resolve()), 'hash': info_hash, 'uri': magnet})
        catalog.write_text(json.dumps(jobs))
        with gallery(binary, cfg, password) as api:
            def finished():
                task = next(t for t in api('magnet_list', {})['tasks'] if t['id'] == task_id)
                assert task['status'] != 'failed', task.get('error')
                return task['status'] == 'done'

            wait(finished, 'old aria2 task to finish over µTP')
            published = album / source.name
            assert list(album.iterdir()) == [published], 'legacy control file leaked into album'
            assert hashlib.sha256(published.read_bytes()).digest() == hashlib.sha256(source.read_bytes()).digest()
            reused = source.stat().st_size - handle.status().total_payload_upload
            assert reused >= 1024 * 1024, 'new worker downloaded the legacy file from zero'
            assert any(isinstance(a, lt.peer_connect_alert) and '(utp)' in a.message().lower()
                       for a in session.pop_alerts()), 'seeder saw no µTP connection'
            print(f'PASS old aria2 checkpoint resumed with a µTP-only peer; reused {reused} bytes', flush=True)

    # A legacy job may only have created its destination before Gallery stopped.
    # Rechecking that empty file disconnects the sole peer that supplied metadata.
    empty_id = secrets.token_hex(32)
    empty_stage = store / empty_id
    empty_stage.mkdir(mode=0o700)
    (empty_stage / source.name).touch()
    empty_album = data / 'legacy-empty'
    empty_album.mkdir()
    with local_seed(seed, torrent, 'tcp') as (magnet, session, _):
        jobs = json.loads(catalog.read_text())
        jobs.append({'id': empty_id, 'name': source.name, 'dir': empty_album.name, 'status': 'waiting',
                     'owner': 'fixture', 'library': str(data.resolve()), 'hash': info_hash, 'uri': magnet})
        catalog.write_text(json.dumps(jobs))
        with gallery(binary, cfg, password) as api:
            def empty_finished():
                job = next(t for t in api('magnet_list', {})['tasks'] if t['id'] == empty_id)
                assert job['status'] != 'failed', job.get('error')
                return job['status'] == 'done'

            wait(empty_finished, 'empty legacy file to finish with its original TCP peer')
            assert (empty_album / source.name).read_bytes() == source.read_bytes()
            connections = [alert for alert in session.pop_alerts() if isinstance(alert, lt.peer_connect_alert)]
            assert len(connections) == 1, 'empty legacy payload disconnected the metadata peer'
            print('PASS empty legacy file completes with the original metadata peer', flush=True)


def check_queue_controls(binary, cfg, password, seed, data, torrent, source):
    for name in ('paused', 'queued'):
        (data / name).mkdir()
    with local_seed(seed, torrent, 'utp') as (magnet, _, handle), contextlib.ExitStack() as services:
        api = services.enter_context(gallery(binary, cfg, password))
        bare = 'magnet:?xt=urn:btih:' + str(torrent.info_hashes().v1)

        def add(link, album):
            return api('magnet_add', {'magnet': link, 'dir': album})

        def task(task_id):
            item = next(t for t in api('magnet_list', {})['tasks'] if t['id'] == task_id)
            assert item['status'] != 'failed', item.get('error')
            return item

        first = add(bare, 'paused')['task']['id']
        blockers = [add('magnet:?xt=urn:btih:' + secrets.token_hex(20), 'queued')['task']['id'] for _ in range(9)]

        def all_started():
            tasks = api('magnet_list', {})['tasks']
            active = {item['id'] for item in tasks
                      if item['status'] == 'downloading' and item.get('metadata_connections') == 0}
            return active == {first, *blockers}

        wait(all_started, 'ten concurrent magnets looking for metadata')
        queued = add(magnet, 'queued')['task']['id']
        assert task(queued)['status'] == 'waiting'
        merged = add(magnet, 'paused')
        assert merged['task']['id'] == first and merged['trackers_added'] == 1
        assert add(magnet, 'paused')['trackers_added'] == 0
        def downloading():
            item = task(first)
            return item['completed_bytes'] >= source.stat().st_size // 3 and item.get('download_bytes_per_second', 0) > 0

        wait(downloading, 'added tracker to find the µTP seed and report its payload rate')
        assert task(first)['name'] == source.name, 'transfer still shows the hash after discovering the filename'
        live_file = data / 'paused' / source.name
        inode = live_file.stat().st_ino
        assert task(first)['files_visible'], 'partial download is missing from its album'
        api('magnet_pause', {'id': first})
        wait(lambda: task(first)['status'] == 'paused', 'first magnet to pause')
        wait(lambda: task(queued)['status'] == 'done', 'queued download to take the released slot')
        assert (data / 'queued' / source.name).read_bytes() == source.read_bytes()
        assert live_file.stat().st_ino == inode and task(first)['files_visible']
        for blocker in blockers:
            api('magnet_cancel', {'id': blocker})
        services.close()
        api = services.enter_context(gallery(binary, cfg, password))
        paused = task(first)
        assert paused['status'] == 'paused' and paused['name'] == source.name
        assert live_file.stat().st_ino == inode and paused['files_visible']
        assert 'download_bytes_per_second' not in paused
        wait(lambda: not handle.get_peer_info(), 'paused worker to disconnect')
        before_resume = handle.status().total_payload_upload
        api('magnet_resume', {'id': first})
        wait(lambda: task(first)['status'] == 'done', 'manually resumed job to finish')
        assert live_file.stat().st_ino == inode and live_file.read_bytes() == source.read_bytes()
        reused = source.stat().st_size - (handle.status().total_payload_upload - before_resume)
        assert reused >= 1024 * 1024, 'manual resume downloaded the whole file again'
        print(f'PASS 10 concurrent magnets, live tracker update, pause lets the 11th start, pause survives restart, µTP resume reused {reused} bytes', flush=True)


def check_last_piece(binary, cfg, password, seed, data, replace_file=False):
    album = data / ('replaced-file' if replace_file else 'last-piece')
    album.mkdir()
    source = seed / 'one-hundred-pieces.bin'
    piece_size = 32 * 1024
    payload = secrets.token_bytes(100 * piece_size)
    digest = hashlib.sha256(payload).digest()
    source.write_bytes(payload)
    files = lt.file_storage()
    files.add_file(source.name, len(payload))
    metainfo = lt.create_torrent(files, piece_size, lt.create_torrent.v1_only)
    lt.set_piece_hashes(metainfo, str(seed))
    torrent = lt.torrent_info(metainfo.generate())
    assert torrent.num_pieces() == 100
    # Keep all offsets and lengths valid, but make the last piece fail the peer's hash check.
    with source.open('r+b') as out:
        out.seek(-1, os.SEEK_END)
        out.write(bytes([payload[-1] ^ 1]))

    with local_seed(seed, torrent, 'tcp', partial=True) as (magnet, _, handle), gallery(binary, cfg, password) as api:
        task_id = api('magnet_add', {'magnet': magnet, 'dir': album.name})['task']['id']

        def task():
            return next(t for t in api('magnet_list', {})['tasks'] if t['id'] == task_id)

        def missing_piece():
            item = task()
            assert item['status'] != 'failed', item.get('error')
            assert item['status'] != 'done', 'Gallery completed a torrent while the last piece was unavailable'
            return item if item['completed_bytes'] == len(payload) - piece_size else None

        blocked = wait(missing_piece, '99 of 100 pieces')
        assert blocked['total_bytes'] == len(payload) and blocked['status'] == 'downloading'
        assert blocked['files_visible'] and blocked['result']['path'] == album.name + '/' + source.name
        assert 'metadata_connections' not in blocked and blocked['transfer_connections'] >= 0
        metadata = data / '.gallery-magnets' / (task_id + '.lt-metadata')
        assert hashlib.sha1(metadata.read_bytes()).hexdigest() == str(torrent.info_hashes().v1)
        live_file = album / source.name
        inode = live_file.stat().st_ino
        with live_file.open('rb') as reader:
            assert reader.read(len(payload) - piece_size) == payload[:-piece_size], 'verified pieces not visible in album'
        assert not handle.have_piece(99)
        if replace_file:
            moved = live_file.with_suffix('.moved')
            live_file.rename(moved)
            live_file.write_bytes(b'new album file')
        handle.add_piece(99, payload[-piece_size:], 0)
        if replace_file:
            def retained():
                item = task()
                return item if item['status'] == 'failed' else None

            failed = wait(retained, 'a recoverable album file conflict')
            assert failed['has_partial'] and failed['retryable'] and live_file.read_bytes() == b'new album file'
            live_file.rename(album / 'keep.bin')
            moved.rename(live_file)
            sent = handle.status().total_payload_upload
            response = api('magnet_add', {'magnet': magnet, 'dir': album.name})
            assert response['resumed'] and response['task']['id'] == task_id

        def done():
            item = task()
            assert item['status'] != 'failed', item.get('error')
            return item['status'] == 'done'

        wait(done, 'the last verified piece to complete the existing task')
        assert live_file.stat().st_ino == inode, 'completion replaced the visible album file'
        assert hashlib.sha256(live_file.read_bytes()).digest() == digest
        wait(lambda: not handle.get_peer_info(), 'completed Gallery worker to disconnect', 10)
        if replace_file:
            assert handle.status().total_payload_upload == sent and (album / 'keep.bin').read_bytes() == b'new album file'
            print('PASS replacing the album file preserved its checkpoint; re-adding resumed the same inode without retransmitting payload', flush=True)
        else:
            print('PASS 99/100 pieces remain visible in the album; the final piece completes the same inode with matching SHA-256 and disconnects', flush=True)


def run(binary, restart, legacy_aria2):
    with tempfile.TemporaryDirectory(prefix='gallery-magnet-transports-') as tmp:
        work = Path(tmp)
        seed, data, state = work / 'seed', work / 'data', work / 'state'
        for folder in [seed, data, state]:
            folder.mkdir()
        with socket.socket() as sock:
            sock.bind(('127.0.0.1', 0))
            port = sock.getsockname()[1]
        password = secrets.token_hex(20)
        cfg = work / 'config.json'
        cfg.write_text(json.dumps({'root': str(data), 'state_dir': str(state), 'listen': f'127.0.0.1:{port}',
                                   'username': 'fixture', 'password': password, 'allow_all': True}))
        cfg.chmod(0o600)
        source = seed / 'album.bin'
        source.write_bytes(secrets.token_bytes(8 * 1024 * 1024 if restart or legacy_aria2 else 1024 * 1024))
        digest = hashlib.sha256(source.read_bytes()).hexdigest()
        files = lt.file_storage()
        files.add_file(source.name, source.stat().st_size)
        metadata = lt.create_torrent(files, 32 * 1024, lt.create_torrent.v1_only)
        # A private metainfo flag disables the seed's metadata exchange extension.
        # The seeder stays on loopback and has no DHT, LSD or public tracker.
        lt.set_piece_hashes(metadata, str(seed))
        torrent = lt.torrent_info(metadata.generate())

        for mode in ['tcp', 'utp']:
            album = data / mode
            album.mkdir()
            with local_seed(seed, torrent, mode) as (magnet, session, handle), contextlib.ExitStack() as services:
                def launch():
                    return services.enter_context(gallery(binary, cfg, password))

                api = launch()
                task_id = api('magnet_add', {'magnet': magnet, 'dir': mode})['task']['id']

                def task():
                    job = next(j for j in api('magnet_list', {})['tasks'] if j['id'] == task_id)
                    if job['status'] == 'failed':
                        raise AssertionError(f"{mode} download failed: {job.get('error')}")
                    return job

                if mode == 'utp' and restart:
                    wait(lambda: task()['completed_bytes'] >= source.stat().st_size // 4, 'partial µTP download')
                    services.close()
                    # With /tmp/gallery-state, a rebuilt container has only the original data mount.
                    state.rename(work / 'previous-state')
                    state.mkdir()
                    sent_before = handle.status().total_payload_upload
                    assert 0 < sent_before < source.stat().st_size, 'expected a partial transfer at shutdown'
                    api = launch()

                wait(lambda: task()['status'] == 'done', mode + ' album publication')
                assert list(album.iterdir()) == [album / source.name], 'unexpected published files'
                assert hashlib.sha256((album / source.name).read_bytes()).hexdigest() == digest
                connections = [a.message().lower() for a in session.pop_alerts() if isinstance(a, lt.peer_connect_alert)]
                assert any('incoming connection' in line and f'({mode})' in line for line in connections), connections
                wait(lambda: not handle.get_peer_info(), mode + ' disconnect after completion', 10)
                report = f'PASS {mode.upper()}-only peer, SHA-256 {digest}, worker disconnected'
                if mode == 'utp' and restart:
                    sent_after = handle.status().total_payload_upload - sent_before
                    assert sent_after < source.stat().st_size - 1024 * 1024, 'restarted from zero'
                    report += f', restarted Gallery and reused at least {source.stat().st_size - sent_after} bytes'
                print(report, flush=True)

        check_last_piece(binary, cfg, password, seed, data)
        check_last_piece(binary, cfg, password, seed, data, replace_file=True)
        if restart:
            check_queue_controls(binary, cfg, password, seed, data, torrent, source)
        if legacy_aria2:
            check_legacy_resume(legacy_aria2, binary, cfg, password, seed, data, torrent, source)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('binary', type=Path)
    parser.add_argument('--restart', action='store_true', help='also verify a partially downloaded µTP task survives restart')
    parser.add_argument('--legacy-aria2', metavar='ARIA2C', help='create a real old-format checkpoint and resume it over µTP')
    args = parser.parse_args()
    run(args.binary.resolve(), args.restart, args.legacy_aria2)
