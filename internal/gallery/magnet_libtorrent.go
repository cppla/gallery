package gallery

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

//go:embed magnet_libtorrent.py
var libtorrentWorker string

// magnetPrepare reserves verified payload paths before any file requests start.
// It returns true when the album and private stage share the same payload inodes.
type magnetPrepare func(files map[string]int64) (linked bool, err error)

func (engine *magnetDownloader) downloadLibtorrent(ctx context.Context, magnet, stage string, progress func(magnetProgress), prepare magnetPrepare) error {
	uri, _, _, err := parseMagnet(magnet)
	if err != nil {
		return err
	}
	stage, err = filepath.Abs(stage)
	if err != nil {
		return err
	}
	nodes, finish := engine.libtorrentDHT(ctx)
	var learned []string
	defer func() { finish(learned) }()
	request := struct {
		Magnet  string   `json:"magnet"`
		Nodes   []string `json:"nodes"`
		Routers []string `json:"routers"`
		Prepare bool     `json:"prepare"`
	}{uri, nodes, engine.routers, prepare != nil}
	cmd := exec.CommandContext(ctx, "python3", "-I", "-B", "-c", libtorrentWorker, stage, strconv.Itoa(os.Getpid()))
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	replies := json.NewEncoder(in)
	if err := replies.Encode(request); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	decoder := json.NewDecoder(out)
	var reported, invalid, prepared bool
	var prepareErr error
samples:
	for {
		var sample struct {
			TransferConnections *int             `json:"transfer_connections"`
			Files               map[string]int64 `json:"files"`
			Done                bool             `json:"done"`
			Peers               *int             `json:"peers"`
			Completed           *int64           `json:"completed"`
			Total               *int64           `json:"total"`
			Rate                *int64           `json:"rate"`
			Name                string           `json:"name"`
			Nodes               []string         `json:"nodes"`
		}
		if err := decoder.Decode(&sample); err != nil {
			if !errors.Is(err, io.EOF) {
				invalid = true
				_ = cmd.Process.Kill()
			}
			break
		}
		switch {
		case sample.Files != nil:
			if prepare == nil || prepared {
				invalid = true
				_ = cmd.Process.Kill()
				break samples
			}
			prepared = true
			var linked bool
			linked, prepareErr = prepare(sample.Files)
			if prepareErr == nil {
				prepareErr = replies.Encode(struct {
					Linked bool `json:"linked"`
				}{linked})
			}
			if prepareErr != nil {
				// The child is waiting for permission to use the stage. Closing
				// the pipe lets it tear down its session without starting a write.
				_ = in.Close()
			}
		case sample.Nodes != nil:
			learned = sample.Nodes
		case sample.Peers != nil && *sample.Peers >= 0:
			if progress != nil {
				progress(magnetProgress{metadataConnections: sample.Peers})
			}
		case sample.Completed != nil && sample.Total != nil && *sample.Completed >= 0 && *sample.Completed <= *sample.Total:
			reported = sample.Done && *sample.Completed == *sample.Total
			if progress != nil {
				progress(magnetProgress{completed: *sample.Completed, total: *sample.Total, name: sample.Name,
					transferConnections: sample.TransferConnections, downloadBytesPerSecond: sample.Rate})
			}
		}
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if prepareErr != nil {
		return prepareErr
	}
	if invalid {
		return errors.New("无法读取磁力下载进度")
	}
	if err == nil {
		if !reported || (prepare != nil && !prepared) {
			return errors.New("下载引擎未确认完成")
		}
		// The queue removes metadata with the stage after publication. Keeping
		// it until then lets a concurrent pause resume a fully verified file.
		return nil
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return err
	}
	switch exit.ExitCode() {
	case 9:
		return magnetTransferInterruption("下载目录空间不足")
	case 13:
		return errors.New("无法写入下载目录")
	case 32:
		return errors.New("下载内容校验失败")
	case 75, -1:
		return magnetTransferInterruption("下载连接中断")
	default:
		return fmt.Errorf("磁力下载失败（libtorrent 代码 %d）", exit.ExitCode())
	}
}
