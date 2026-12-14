package gallery

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestMagnetProgressSeparatesMetadataConnectionsFromPayload(t *testing.T) {
	stage := t.TempDir()
	lines := strings.Join([]string{
		"[#abc123 0B/0B CN:0 SD:0 DL:0B]",
		"FILE: [MEMORY][METADATA]album",
		"[#abc123 0B/0B SD:0]",
		"FILE: [MEMORY][METADATA]album",
		"[#abc123 0B/0B CN:999999999999999999999]",
		"FILE: [MEMORY][METADATA]album",
		"[#abc123 1024B/1024B(100%) CN:1]",
		"FILE: [MEMORY][METADATA]album",
		"[#123def 10B/100B(10%) CN:2 DL:4096B ETA:1s]",
		"FILE: " + filepath.Join(stage, "album", "photo.png"),
		strings.Repeat("x", 8192),
		"[#123def 210B/100B(210%) CN:1]",
		"FILE: /album/photo.png",
		"[#123def 1B/999999999999999999999B(0%) CN:1]",
		"FILE: /album/photo.png",
	}, "\n")
	var payloads [][2]int64
	var connections []int
	total := readMagnetProgress(strings.NewReader(lines), stage, func(sample magnetProgress) {
		if sample.metadataConnections != nil {
			connections = append(connections, *sample.metadataConnections)
			if sample.completed != 0 || sample.total != 0 || sample.downloadBytesPerSecond != nil {
				t.Fatalf("metadata sample contained payload bytes: %v", sample)
			}
		} else {
			payloads = append(payloads, [2]int64{sample.completed, sample.total})
			if sample.name != "album" {
				t.Errorf("aria2 top-level payload name = %q", sample.name)
			}
			if sample.downloadBytesPerSecond == nil || *sample.downloadBytesPerSecond != 4096 {
				t.Errorf("aria2 payload download rate = %v", sample.downloadBytesPerSecond)
			}
		}
	})
	if total != 100 || !reflect.DeepEqual(payloads, [][2]int64{{10, 100}}) || !reflect.DeepEqual(connections, []int{0, 1}) {
		t.Fatalf("unexpected payloads %v, total %d, metadata connections %v", payloads, total, connections)
	}
}

func TestLibtorrentWaitsForAlbumPreparation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell fixture")
	}
	bin, stage := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := `#!/bin/sh
set -eu
IFS= read -r request
case "$request" in *'"prepare":true'*) ;; *) exit 32 ;; esac
if [ "${SKIP_MANIFEST:-}" != 1 ]; then
  echo '{"files":{"album/photo.png":17,"album/empty":0}}'
  IFS= read -r reply || exit 75
  [ "$reply" = '{"linked":true}' ]
fi
echo '{"done":true,"completed":17,"total":17}'
`
	if err := os.WriteFile(filepath.Join(bin, "python3"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	engine := &magnetDownloader{}
	const link = "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"
	denied := errors.New("album unavailable")
	for _, tc := range []struct {
		name string
		skip bool
		err  error
	}{
		{name: "approved"},
		{name: "refused", err: denied},
		{name: "missing manifest", skip: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.skip {
				t.Setenv("SKIP_MANIFEST", "1")
			}
			called := false
			err := engine.downloadLibtorrent(context.Background(), link, stage, nil, func(files map[string]int64) (bool, error) {
				called = true
				if !reflect.DeepEqual(files, map[string]int64{"album/photo.png": 17, "album/empty": 0}) {
					t.Errorf("unexpected manifest: %v", files)
				}
				return true, tc.err
			})
			if called == tc.skip || (tc.skip && err == nil) || (!tc.skip && !errors.Is(err, tc.err)) {
				t.Fatalf("preparation called=%v, got %v", called, err)
			}
		})
	}
}

func TestLibtorrentDiskFullIsResumable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell fixture")
	}
	bin, stage := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := "#!/bin/sh\nIFS= read -r request\nexit \"$WORKER_EXIT\"\n"
	if err := os.WriteFile(filepath.Join(bin, "python3"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	engine := &magnetDownloader{}
	const link = "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"
	for code, resumable := range map[string]bool{"9": true, "13": false, "32": false} {
		t.Setenv("WORKER_EXIT", code)
		err := engine.downloadLibtorrent(context.Background(), link, stage, nil, nil)
		var interrupted magnetTransferInterruption
		if err == nil || errors.As(err, &interrupted) != resumable {
			t.Errorf("worker exit %s: got %v, expected resumable=%t", code, err, resumable)
		}
	}
}

func TestMagnetDownloaderRunsPrivateCancellableJob(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell fixture")
	}
	bin, stage := t.TempDir(), t.TempDir()
	engine := &magnetDownloader{}
	magnet := "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("EXPECTED_MAGNET", magnet)
	t.Setenv("EXPECTED_TRACKER_TIMEOUTS", "/")
	script := `#!/bin/sh
set -eu
IFS= read -r link
[ "$link" = "$EXPECTED_MAGNET" ]
bootstrap=0
connect= read_timeout=
for arg in "$@"; do
  case "$arg" in
    --dir=*) dest=${arg#--dir=} ;;
    --dht-entry-point=router.bittorrent.com:6881) bootstrap=1 ;;
    --bt-tracker-connect-timeout=*) connect=${arg#*=} ;;
    --bt-tracker-timeout=*) read_timeout=${arg#*=} ;;
    magnet:*) exit 1 ;;
  esac
done
[ "$bootstrap" = 1 ]
[ "$connect/$read_timeout" = "$EXPECTED_TRACKER_TIMEOUTS" ]
[ "$PWD" != "$dest" ]
if [ "${HOLD_JOB:-}" = 1 ]; then exec sleep 20; fi
if [ -n "${TRANSFER_EXIT:-}" ]; then exit "$TRANSFER_EXIT"; fi
printf 'photo fixture' > "$dest/photo.png"
`
	if err := os.WriteFile(filepath.Join(bin, "aria2c"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	var final [2]int64
	if err := engine.download(context.Background(), magnet, stage, func(sample magnetProgress) {
		final = [2]int64{sample.completed, sample.total}
	}); err != nil || final != [2]int64{13, 13} {
		t.Fatalf("short job %v, progress %v", err, final)
	}
	if err := engine.download(context.Background(), magnet+"\n"+magnet, stage, nil); err == nil {
		t.Fatal("expected a single-line URI")
	}
	for code, canResume := range map[string]bool{"2": true, "5": true, "6": true, "7": true, "19": true, "9": true, "13": false, "32": false} {
		t.Setenv("TRANSFER_EXIT", code)
		err := engine.download(context.Background(), magnet, stage, nil)
		var interrupted magnetTransferInterruption
		if err == nil || errors.As(err, &interrupted) != canResume {
			t.Fatalf("aria2 exit %s: got %v, should preserve checkpoint: %t", code, err, canResume)
		}
	}
	t.Setenv("TRANSFER_EXIT", "")
	const tracker = "&tr=https%3A%2F%2Ftracker.example%2Fannounce"
	magnet += tracker
	for _, tc := range []struct{ suffix, timeouts string }{
		{"", "/"},
		{tracker, "/"},
		{"&tr=https%3A%2F%2Fbackup.example%2Fannounce", "15/20"},
	} {
		link := magnet + tc.suffix
		t.Setenv("EXPECTED_MAGNET", link)
		t.Setenv("EXPECTED_TRACKER_TIMEOUTS", tc.timeouts)
		if err := engine.download(context.Background(), link, stage, nil); err != nil {
			t.Fatalf("tracker fallback %q: %v", tc.suffix, err)
		}
	}
	t.Setenv("HOLD_JOB", "1")
	t.Setenv("EXPECTED_MAGNET", magnet)
	t.Setenv("EXPECTED_TRACKER_TIMEOUTS", "/")
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if err := engine.download(ctx, magnet, stage, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancelled job: %v", err)
	}
}
