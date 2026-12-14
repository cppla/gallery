package gallery

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	ariaProgress     = regexp.MustCompile(`^\[#[0-9a-f]+ ([0-9]+)B/([0-9]+)B[( ]`)
	ariaConnections  = regexp.MustCompile(` CN:([0-9]+)(?: |\])`)
	ariaDownloadRate = regexp.MustCompile(` DL:([0-9]+)B(?: |\])`)
)

type magnetTransferInterruption string

func (e magnetTransferInterruption) Error() string { return string(e) }

// download leaves the verified torrent contents in a private job directory.
// aria2 manages its resume control files there until successful completion.
func (engine *magnetDownloader) download(ctx context.Context, magnet, stage string, progress func(magnetProgress)) error {
	// aria2 reads one URI per line and supports additional URIs separated by tabs.
	u, err := url.Parse(magnet)
	if err != nil || !strings.HasPrefix(magnet, "magnet:?") || strings.ContainsAny(magnet, "\r\n\t\x00") {
		return errors.New("无效的磁力链接")
	}
	stage, err = filepath.Abs(stage)
	if err != nil {
		return err
	}
	state, err := os.MkdirTemp("", "gallery-aria2-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(state)
	dhtFile := filepath.Join(state, "dht.dat")
	finishDHT := engine.warmDHT(dhtFile)
	defer finishDHT()
	engine.bootstrapDHT(ctx, dhtFile)

	cmd := exec.CommandContext(ctx, "aria2c",
		"--no-conf", "--no-netrc=true", "--enable-rpc=false",
		"--dir="+stage, "--input-file=-", "--max-concurrent-downloads=1",
		"--seed-time=0", "--bt-save-metadata=false", "--bt-load-saved-metadata=false",
		"--dht-file-path="+dhtFile, "--dht-file-path6="+filepath.Join(state, "dht6.dat"),
		"--check-integrity=true", "--auto-save-interval=10", "--file-allocation=none",
		"--auto-file-renaming=false", "--stop-with-process="+strconv.Itoa(os.Getpid()),
		"--console-log-level=warn", "--download-result=hide", "--human-readable=false",
		"--enable-color=false", "--show-console-readout=false", "--summary-interval=1")
	cmd.Dir = state
	// A tracker may be reachable but return no peers. Bootstrap DHT alongside
	// tracker discovery even if no previous routing table was available.
	cmd.Args = append(cmd.Args, "--dht-entry-point=router.bittorrent.com:6881")
	trackers := u.Query()["tr"]
	if len(trackers) > 1 && slices.ContainsFunc(trackers[1:], func(tr string) bool { return tr != trackers[0] }) {
		// aria2 retries an unresponsive HTTP(S) tracker before trying the next tier.
		// Keep the full default wait when the link supplies only one tracker.
		cmd.Args = append(cmd.Args, "--bt-tracker-connect-timeout=15", "--bt-tracker-timeout=20")
	}
	// Keep tracker credentials out of the process arguments and server logs.
	cmd.Stdin = strings.NewReader(magnet + "\n")
	// Allow aria2 to flush its resume file when Gallery shuts down.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	total := readMagnetProgress(out, stage, progress)
	err = cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			// Raw aria2 diagnostics can contain tracker URLs and private passkeys.
			switch exit.ExitCode() {
			case 2:
				return magnetTransferInterruption("连接种源超时")
			case 5, 6, 7, 19:
				return magnetTransferInterruption("下载连接中断")
			case 9:
				return magnetTransferInterruption("下载目录空间不足")
			case 13, 15, 16, 17, 18:
				return errors.New("无法写入下载目录")
			case 32:
				return errors.New("下载内容校验失败")
			default:
				return fmt.Errorf("磁力下载失败（aria2 代码 %d）", exit.ExitCode())
			}
		}
		return err
	}
	if progress != nil {
		if total == 0 {
			// A small transfer can finish between status summaries.
			err := filepath.WalkDir(stage, func(path string, entry fs.DirEntry, err error) error {
				if err != nil || !entry.Type().IsRegular() {
					return err
				}
				info, err := entry.Info()
				if err == nil {
					total += info.Size()
				}
				return err
			})
			if err != nil {
				return err
			}
		}
		progress(magnetProgress{completed: total, total: total})
	}
	return nil
}

func readMagnetProgress(out io.Reader, stage string, progress func(magnetProgress)) int64 {
	reader := bufio.NewReader(out)
	var lastTotal int64
	var sample magnetProgress
	for {
		line, more, err := reader.ReadLine()
		if err != nil {
			return lastTotal
		}
		// An unrelated diagnostic (e.g. a very long file path) must not block
		// draining the child process or require an unbounded buffer.
		if more {
			sample = magnetProgress{}
			for more && err == nil {
				_, more, err = reader.ReadLine()
			}
			continue
		}
		if progress == nil {
			continue
		}
		if file, ok := bytes.CutPrefix(line, []byte("FILE: ")); ok {
			if sample.metadataConnections != nil && bytes.HasPrefix(file, []byte("[MEMORY][METADATA]")) {
				// Metadata sizes belong to aria2's in-memory .torrent, not to the album.
				progress(magnetProgress{metadataConnections: sample.metadataConnections})
			} else if sample.total > 0 && filepath.IsAbs(string(file)) {
				// aria2's FILE line names the first payload of a multi-file torrent.
				// Only display the top-level name inside this task's private stage.
				name := ""
				if rel, ok := strings.CutPrefix(string(file), stage+string(filepath.Separator)); ok {
					name, _, _ = strings.Cut(rel, string(filepath.Separator))
				}
				progress(magnetProgress{completed: sample.completed, total: sample.total, name: name,
					downloadBytesPerSecond: sample.downloadBytesPerSecond})
				lastTotal = sample.total
			}
		}
		sample = magnetProgress{}
		match := ariaProgress.FindSubmatch(line)
		if match == nil {
			continue
		}
		completed, err1 := strconv.ParseInt(string(match[1]), 10, 64)
		total, err2 := strconv.ParseInt(string(match[2]), 10, 64)
		if err1 != nil || err2 != nil || completed > total {
			continue
		}
		sample.completed, sample.total = completed, total
		if dl := ariaDownloadRate.FindSubmatch(line); dl != nil {
			if rate, err := strconv.ParseInt(string(dl[1]), 10, 64); err == nil {
				sample.downloadBytesPerSecond = &rate
			}
		}
		if cn := ariaConnections.FindSubmatch(line); cn != nil {
			if count, err := strconv.Atoi(string(cn[1])); err == nil {
				sample.metadataConnections = &count
			}
		}
	}
}
