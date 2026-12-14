"""One isolated libtorrent session for one Gallery magnet task."""
import errno
import hashlib
import ipaddress
import json
import os
import signal
import stat
import sys
import time

import libtorrent as lt


MAX_METADATA = 30 << 20  # libtorrent default, also used by the Go store
INTERRUPTED = 75


class TransferError(Exception):
    def __init__(self, code):
        self.code = code


def storage_exit_code(error):
    return 9 if error in (errno.ENOSPC, errno.EDQUOT) else 13


def emit(**sample):
    print(json.dumps(sample, separators=(",", ":")), flush=True)


def load_metadata(control, expected):
    try:
        fd = os.open(control, os.O_RDONLY | os.O_NOFOLLOW)
    except FileNotFoundError:
        return None
    with os.fdopen(fd, "rb") as f:
        info = os.fstat(f.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or not 0 < info.st_size <= MAX_METADATA:
            raise TransferError(32)
        raw = f.read(MAX_METADATA + 1)
    if hashlib.sha1(raw).hexdigest() != expected:
        raise TransferError(32)
    # Preserve the original info dictionary bytes: their SHA-1 is the BTIH.
    return lt.torrent_info(b"d4:info" + raw + b"e")


def save_metadata(control, raw, expected):
    if not 0 < len(raw) <= MAX_METADATA or hashlib.sha1(raw).hexdigest() != expected:
        raise TransferError(32)
    temp = control + ".tmp"
    # This sibling belongs to the job. It cannot collide with a payload name.
    try:
        os.unlink(temp)
    except FileNotFoundError:
        pass
    fd = os.open(temp, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    with os.fdopen(fd, "wb") as f:
        f.write(raw)
        f.flush()
        os.fsync(f.fileno())
    os.replace(temp, control)
    parent = os.open(os.path.dirname(control), os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(parent)
    finally:
        os.close(parent)


def describe_payload(info):
    if info is None:
        return None, 0, ""
    files = info.files()
    wanted = {}
    for i in range(files.num_files()):
        name = files.file_path(i)
        if (files.file_flags(i) & lt.file_storage.flag_symlink
                or any(p in ("", ".", "..") for p in name.split("/"))
                or any(c in name for c in "\\\x00\r\n")):
            raise TransferError(32)
        if not files.file_flags(i) & lt.file_storage.flag_pad_file:
            wanted[name] = files.file_size(i)
    # Use libtorrent's validated local paths, including its legacy encoding
    # normalization. Only a single top-level file or folder identifies the job.
    roots = {name.partition("/")[0] for name in wanted}
    name = roots.pop() if len(roots) == 1 else ""
    return wanted, sum(wanted.values()), name if len(name) <= 512 else ""


def legacy_control(file, expected):
    fd = os.open(file, os.O_RDONLY | os.O_NOFOLLOW)
    with os.fdopen(fd, "rb") as f:
        header = f.read(30)
    return (len(header) == 30 and header[:2] == b"\0\1" and header[5] & 1
            and int.from_bytes(header[6:10], "big") == 20 and header[10:].hex() == expected)


def prepare_payload(wanted, requested):
    if not requested:
        return False
    emit(files=wanted)
    line = sys.stdin.readline()
    if not line:
        raise TransferError(INTERRUPTED)
    linked = json.loads(line)["linked"]
    if type(linked) is not bool:
        raise TransferError(32)
    return linked


def has_existing_payload(stage, wanted):
    for name, size in wanted.items():
        if size:
            try:
                info = os.lstat(os.path.join(stage, name))
            except FileNotFoundError:
                continue
            if stat.S_ISREG(info.st_mode) and info.st_size > 0:
                return True
    return False


def check_payload(stage, wanted, expected, linked):
    # Only verified torrent files may be published. Pad blocks are virtual.
    found = set()
    roots = {name.split("/", 1)[0] for name in wanted}
    directories = set()
    for name in wanted:
        parent = os.path.dirname(name)
        while parent and parent not in directories:
            directories.add(parent)
            parent = os.path.dirname(parent)
    controls = []
    for root, dirs, files in os.walk(stage):
        for name in dirs:
            directory = os.path.join(root, name)
            if os.path.islink(directory) or os.path.relpath(directory, stage) not in directories:
                raise TransferError(32)
        for name in files:
            file = os.path.join(root, name)
            rel = os.path.relpath(file, stage)
            info = os.lstat(file)
            if not stat.S_ISREG(info.st_mode):
                raise TransferError(32)
            # A user may have removed an album name during transfer. The
            # private inode can still be verified; Go rechecks album ownership
            # before completing publication.
            if rel in wanted and info.st_size == wanted[rel] and (info.st_nlink == 1 or linked and info.st_nlink == 2):
                found.add(rel)
            elif (rel not in wanted and info.st_nlink == 1 and rel.endswith(".aria2") and rel[:-6] in roots
                    and legacy_control(file, expected)):
                controls.append(file)
            else:
                raise TransferError(32)
    if found != wanted.keys():
        raise TransferError(32)
    for file in controls:
        os.unlink(file)


def routing_nodes(session):
    flag = lt.save_state_flags_t.save_dht_state
    # The Python bindings do not expose the C++ UDP endpoint vector on all builds.
    state = session.save_state(flag)
    dht = state.get(b"dht state", {})
    nodes = []
    for field, size in ((b"nodes", 6), (b"nodes6", 18)):
        for compact in dht.get(field, []):
            if len(compact) != size:
                continue
            ip = ipaddress.ip_address(compact[:-2])
            port = int.from_bytes(compact[-2:], "big")
            nodes.append(f"[{ip}]:{port}" if ip.version == 6 else f"{ip}:{port}")
            if len(nodes) == 128:
                return nodes
    return nodes


def transfer(stage, parent):
    request = json.loads(sys.stdin.readline())
    params = lt.parse_magnet_uri(request["magnet"])
    expected = str(params.info_hashes.v1)
    control = stage + ".lt-metadata"
    info = load_metadata(control, expected)
    wanted, total, name = describe_payload(info)
    # A restored torrent may start checking or writing immediately at add_torrent.
    # First let Gallery revalidate its private files and reserve the album names.
    prepare = request.get("prepare", False)
    linked = prepare_payload(wanted, prepare) if wanted is not None else False
    with os.scandir(stage) as existing:
        recheck_old_payload = info is None and next(existing, None) is not None
    settings = {
        "listen_interfaces": "0.0.0.0:0,[::]:0",
        "enable_outgoing_tcp": True, "enable_incoming_tcp": True,
        "enable_outgoing_utp": True, "enable_incoming_utp": True,
        "enable_lsd": False, "enable_upnp": False, "enable_natpmp": False,
        "dht_bootstrap_nodes": ",".join(request["routers"] or []),
        "max_metadata_size": MAX_METADATA, "max_web_seed_connections": 0,
        # While validating newly received metadata, local file priorities are
        # zero. Keep the metadata seed connected across that brief transition.
        "close_redundant_connections": False,
        "announce_to_all_tiers": True, "stop_tracker_timeout": 1,
        "alert_mask": lt.alert_category.status | lt.alert_category.error | lt.alert_category.storage | lt.alert_category.dht,
    }
    # A validated magnet supplies only its own permitted tracker URLs.
    params.save_path = stage
    params.flags &= ~(lt.torrent_flags.auto_managed | lt.torrent_flags.paused)
    params.flags |= lt.torrent_flags.override_web_seeds
    if info is None:
        # Receive metadata before allowing payload requests. Never auto-unset
        # upload mode while the file list is unvalidated.
        params.flags |= lt.torrent_flags.upload_mode | lt.torrent_flags.default_dont_download
    else:
        params.ti = info
    session = lt.session(settings)
    # Previously contacted nodes are routing contacts, not permanent routers.
    for endpoint in request["nodes"] or []:
        host, port = endpoint.rsplit(":", 1)
        session.add_dht_node((host.strip("[]"), int(port)))
    handle = session.add_torrent(params)
    previous = None
    last_report = 0
    next_lookup = time.monotonic() + 10
    lookups = 0
    saw_bootstrap = False
    try:
        while os.getppid() == parent:
            session.wait_for_alert(500)
            bootstrapped = False
            for alert in session.pop_alerts():
                if isinstance(alert, lt.dht_bootstrap_alert) and not saw_bootstrap:
                    saw_bootstrap = bootstrapped = True
                if isinstance(alert, (lt.file_error_alert, lt.torrent_error_alert)):
                    raise TransferError(storage_exit_code(alert.error.value()))
            status = handle.status(lt.torrent_handle.query_accurate_download_counters)
            if status.errc.value():
                raise TransferError(storage_exit_code(status.errc.value()))
            if wanted is None and status.has_metadata:
                info = handle.torrent_file()
                wanted, total, name = describe_payload(info)
                # Rechecking disconnects the metadata peer. Empty files or old
                # control records alone contain no pieces worth checking.
                recheck_old_payload = recheck_old_payload and has_existing_payload(stage, wanted)
                save_metadata(control, info.metadata(), expected)
                linked = prepare_payload(wanted, prepare)
                # Keep the metadata peer connected while enabling the files.
                handle.prioritize_files([4] * info.num_files())
                handle.unset_flags(lt.torrent_flags.upload_mode | lt.torrent_flags.default_dont_download)
                if recheck_old_payload:
                    handle.force_recheck()
                continue
            if wanted is not None and status.is_seeding:
                handle.pause()
                return wanted, expected, linked
            # A cold session's first lookup can precede DHT bootstrap. This
            # applies both to a new magnet and a resumed transfer. Let local
            # piece checking finish before spending the bounded retry budget.
            now = time.monotonic()
            discovering = status.state in (lt.torrent_status.downloading_metadata, lt.torrent_status.downloading)
            if discovering and status.num_peers == 0 and lookups < 3 and (bootstrapped or now >= next_lookup):
                handle.force_dht_announce()
                lookups += 1
                next_lookup = now + 10 * 2**lookups
            if wanted is None:
                sample = {"peers": status.num_peers}
            else:
                sample = {"completed": status.total_wanted_done, "total": total, "name": name,
                          "rate": status.download_payload_rate}
                if status.state == lt.torrent_status.downloading:
                    sample["transfer_connections"] = status.num_peers
            if sample != previous and now - last_report >= 0.5:
                emit(**sample)
                previous, last_report = sample, now
        raise TransferError(INTERRUPTED)
    finally:
        session.remove_torrent(handle)
        # Session destruction joins libtorrent's network and disk threads before
        # the caller inspects the finished payload.
        try:
            learned = routing_nodes(session)
        except (AttributeError, KeyError, TypeError, ValueError, RuntimeError):
            # DHT serialization differs between libtorrent builds. Losing a
            # routing snapshot must not change the outcome of the transfer.
            learned = []
        emit(nodes=learned)


def interrupted(*_):
    raise TransferError(INTERRUPTED)


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    try:
        stage = sys.argv[1]
        wanted, expected, linked = transfer(stage, int(sys.argv[2]))
        check_payload(stage, wanted, expected, linked)
        total = sum(wanted.values())
        emit(done=True, completed=total, total=total)
    except TransferError as err:
        sys.exit(err.code)
    except OSError as err:
        sys.exit(storage_exit_code(err.errno))
    except Exception:
        # Native diagnostics can contain private tracker URLs or album filenames.
        sys.exit(1)
