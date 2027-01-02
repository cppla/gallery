package gallery

import (
	"bytes"
	"context"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
)

type magnetTask struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Dir          string `json:"dir"`
	Status       string `json:"status"`
	Completed    int64  `json:"completed_bytes"`
	Total        int64  `json:"total_bytes"`
	Result       *Item  `json:"result,omitempty"`
	Error        string `json:"error,omitempty"`
	Retryable    bool   `json:"retryable,omitempty"`
	HasPartial   bool   `json:"has_partial,omitempty"`
	FilesVisible bool   `json:"files_visible,omitempty"`
}

type publicMagnetTask struct {
	magnetTask
	MetadataConnections    *int   `json:"metadata_connections,omitempty"`
	TransferConnections    *int   `json:"transfer_connections,omitempty"`
	DownloadBytesPerSecond *int64 `json:"download_bytes_per_second,omitempty"`
}

// Only the task is returned to browsers. Tracker URLs may contain private keys.
type magnetRecord struct {
	magnetTask
	Owner      string `json:"owner"`
	Library    string `json:"library"`
	URI        string `json:"uri,omitempty"`
	Hash       string `json:"hash"`
	Publishing bool   `json:"publishing,omitempty"`
	Direct     bool   `json:"direct,omitempty"` // New libtorrent tasks can reserve their final album entries before transfer.

	// Current engine measurements are never saved to or restored from the catalog.
	metadataConnections    *int
	transferConnections    *int
	downloadBytesPerSecond *int64
}

func (q *magnetQueue) publicTask(job *magnetRecord) publicMagnetTask {
	task := publicMagnetTask{magnetTask: job.magnetTask}
	if job.Publishing {
		task.Status = "saving"
	} else if job.Status == "cancelled" && q.active[job] != nil {
		task.Status = "cancelling"
	} else if job.Status == "downloading" {
		task.MetadataConnections = job.metadataConnections
		task.TransferConnections = job.transferConnections
		task.DownloadBytesPerSecond = job.downloadBytesPerSecond
	}
	task.Retryable = job.Status == "failed" && job.URI != ""
	return task
}

const (
	magnetConcurrency  = 10
	magnetHistorySize  = 64
	maxMagnetLinkBytes = 16384
)

type magnetProgress struct {
	completed, total       int64
	metadataConnections    *int
	transferConnections    *int
	downloadBytesPerSecond *int64
	name                   string // Top-level payload name reported after metadata discovery.
}

type magnetRunner func(context.Context, string, string, func(magnetProgress), magnetPrepare) error

type magnetQueue struct {
	mu             sync.Mutex
	records        []*magnetRecord // oldest first
	store          *os.Root
	run            magnetRunner
	wake           chan struct{}
	ctx            context.Context
	stop           context.CancelFunc
	workers        sync.WaitGroup
	active         map[*magnetRecord]context.CancelFunc
	unsavedOutcome bool
}

func parseMagnet(raw string) (uri, hash, name string, err error) {
	invalid := errors.New("请输入包含有效 BTIH 的 magnet 链接（支持 BitTorrent v1 或混合种子）")
	raw = strings.TrimSpace(raw)
	if len(raw) > maxMagnetLinkBytes {
		return "", "", "", invalid
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "magnet" || u.Host != "" || u.Path != "" || u.Opaque != "" || u.Fragment != "" {
		return "", "", "", invalid
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return "", "", "", invalid
	}
	for _, xt := range q["xt"] {
		if !strings.HasPrefix(strings.ToLower(xt), "urn:btih:") {
			continue
		}
		id := xt[len("urn:btih:"):]
		var b []byte
		switch len(id) {
		case 40:
			b, err = hex.DecodeString(id)
		case 32:
			b, err = base32.StdEncoding.DecodeString(strings.ToUpper(id))
		default:
			return "", "", "", invalid
		}
		if err != nil {
			return "", "", "", invalid
		}
		next := hex.EncodeToString(b)
		if hash != "" && next != hash {
			return "", "", "", invalid
		}
		hash = next
	}
	if hash == "" {
		return "", "", "", invalid
	}
	params := url.Values{"xt": {"urn:btih:" + hash}}
	name = strings.TrimSpace(q.Get("dn"))
	if len(name) > 512 {
		return "", "", "", invalid
	}
	if name == "" {
		name = hash[:12]
	} else {
		params.Set("dn", name)
	}
	for _, tracker := range q["tr"] {
		t, e := url.Parse(tracker)
		if e == nil && t.Hostname() != "" && (t.Scheme == "udp" || t.Scheme == "https" || t.Scheme == "http") {
			params.Add("tr", tracker)
		}
	}
	uri = "magnet:?" + params.Encode()
	if len(uri) > maxMagnetLinkBytes {
		return "", "", "", invalid
	}
	return uri, hash, name, nil
}

func newMagnetQueue(s *Server, run magnetRunner) (*magnetQueue, error) {
	store, err := openMagnetStore(s.root)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			store.Close()
		}
	}()
	q := &magnetQueue{store: store, run: run, wake: make(chan struct{}, 1), active: make(map[*magnetRecord]context.CancelFunc)}
	file, err := resumeFile(store, "queue.json", os.O_RDONLY)
	var data []byte
	if err == nil {
		const limit = magnetHistorySize * privateRecordMaxBytes
		data, err = io.ReadAll(io.LimitReader(file, limit+1))
		file.Close()
		if len(data) > limit {
			return nil, errors.New("invalid magnet queue size")
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		if err = json.Unmarshal(data, &q.records); err != nil {
			return nil, err
		}
		if len(q.records) > magnetHistorySize {
			return nil, errors.New("invalid magnet queue length")
		}
		seen := map[string]bool{}
		for _, job := range q.records {
			if job == nil || !validResumeID(job.ID) || seen[job.ID] {
				return nil, errors.New("invalid magnet task record")
			}
			seen[job.ID] = true
			// Direct files were published before transfer. Rechecking their private
			// inodes and finishing again cannot create a second copy in the album.
			if job.Publishing && job.Direct && job.FilesVisible {
				job.Publishing, job.Status = false, "waiting"
			}
			switch {
			case job.Publishing:
				// The album may already contain the result. Replaying import could create duplicates.
				job.Status, job.Error, job.Publishing, job.URI = "failed", "保存时服务中断，请先检查目标相册", false, ""
			case job.Status == "waiting" || job.Status == "downloading" || job.Status == "paused":
				if job.Status == "downloading" {
					job.Status = "waiting"
				}
				uri, hash, _, e := parseMagnet(job.URI)
				if e != nil || hash != job.Hash {
					return nil, errors.New("invalid saved magnet link")
				}
				job.URI = uri
			case job.Status != "failed" && job.Status != "cancelled" && job.Status != "done":
				return nil, errors.New("invalid magnet task state")
			}
			if job.HasPartial {
				job.HasPartial = job.Status == "failed" && job.URI != "" && hasMagnetCheckpoint(store, job.ID, job.Hash)
			}
		}
		if err := q.save(); err != nil {
			return nil, err
		}
		for _, job := range q.records {
			if job.Status != "waiting" && job.Status != "paused" && !job.HasPartial {
				q.removeStage(s, job)
			}
		}
	}
	q.ctx, q.stop = context.WithCancel(context.Background())
	for range magnetConcurrency {
		q.workers.Go(func() { q.work(s) })
	}
	q.notify()
	ok = true
	return q, nil
}

// Call while holding mu, or before the worker starts.
func (q *magnetQueue) save() error {
	root := q.store
	data, err := json.Marshal(q.records)
	if err != nil {
		return err
	}
	if err = operationAtomicWrite(context.Background(), root, "queue.json", bytes.NewReader(data), int64(len(data)), 0600); err != nil {
		return err
	}
	if err := syncResumeDirectory(root, "."); err != nil {
		return err
	}
	q.unsavedOutcome = false
	return nil
}

func (q *magnetQueue) close() {
	q.stop()
	q.workers.Wait()
	q.store.Close()
}

func (q *magnetQueue) notify() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *magnetQueue) removeStage(s *Server, job *magnetRecord) {
	if err := q.discardStage(s, job); err != nil {
		slog.Warn("could not clean magnet download staging", "id", job.ID)
	}
}

func (q *magnetQueue) removableRecord(job *magnetRecord) bool {
	return q.active[job] == nil && !job.Publishing && !job.HasPartial &&
		(job.Status == "done" || job.Status == "cancelled" || job.Status == "failed")
}

// Remove the payload before forgetting its owning catalog record. A crash at
// either step must not leave an unrecognized directory that blocks startup.
func (q *magnetQueue) discardStage(s *Server, job *magnetRecord) error {
	// A previous terminal save may have failed. Its durable catalog can still
	// describe a transfer awaiting publication, so keep its inodes until a new
	// write succeeds, including when the user immediately removes its history.
	if q.unsavedOutcome {
		if err := q.save(); err != nil {
			return err
		}
	}
	if job.Direct && job.Status != "done" {
		if err := s.discardDirectMagnet(q.store, job); err != nil {
			return err
		}
		job.FilesVisible, job.Result = false, nil
	}
	if err := removeMagnetStage(q.store, job.ID, job.Direct); err != nil {
		return err
	}
	return syncResumeDirectory(q.store, ".")
}

func (q *magnetQueue) work(s *Server) {
	for {
		select {
		case <-q.ctx.Done():
			return
		case <-q.wake:
		}
		for {
			q.mu.Lock()
			var next *magnetRecord
			for _, job := range q.records {
				if job.Status == "waiting" && q.active[job] == nil {
					next = job
					break
				}
			}
			if next == nil || q.ctx.Err() != nil {
				q.mu.Unlock()
				break
			}
			ctx, cancel := context.WithCancel(q.ctx)
			next.Status, q.active[next] = "downloading", cancel
			q.notify()
			uri := next.URI
			q.mu.Unlock()
			q.download(ctx, s, next, uri)
			cancel()
		}
	}
}

// Re-read the deployment administrator's current rights before download and publication.
// Background jobs never retain the initiating request or its credentials.
func (s *Server) magnetRequest(ctx context.Context, job *magnetRecord) (*http.Request, error) {
	s.mu.RLock()
	opts := cloneMap(s.cfg.Options)
	s.mu.RUnlock()
	if job.Library != s.root.Name() || job.Owner == "" || job.Owner != stringValue(opts["username"]) || boolValue(opts["demo_mode"]) ||
		(!boolValue(opts["allow_upload"]) && !boolValue(opts["allow_all"])) {
		return nil, errors.New("管理员或上传权限已变更")
	}
	opts["allow_upload"] = true
	rs := &requestState{FS: s.root, Username: job.Owner, Authenticated: true, Options: opts}
	r := (&http.Request{}).WithContext(context.WithValue(ctx, ctxKey{}, rs))
	return r, nil
}

func (q *magnetQueue) download(ctx context.Context, s *Server, job *magnetRecord, uri string) {
	var result *Item
	var linked bool
	err := func() error {
		if _, err := s.magnetRequest(ctx, job); err != nil {
			return err
		}
		if job.FilesVisible {
			if _, err := q.store.Lstat(job.ID + magnetDirectSuffix); err != nil {
				return errors.New("找不到原下载的文件记录，请检查相册")
			}
		}
		staging, err := openMagnetStage(q.store, job.ID, job.Direct)
		if err != nil {
			return errors.New("无法打开临时下载目录")
		}
		defer staging.Close()
		stage := staging.Name()
		link, err := url.Parse(uri)
		if err != nil {
			return err
		}
		learnName := link.Query().Get("dn") == ""
		var prepare magnetPrepare
		if job.Direct {
			prepare = func(files map[string]int64) (bool, error) {
				r, err := s.magnetRequest(ctx, job)
				if err != nil {
					return false, err
				}
				item, err := s.prepareDirectMagnet(r, q.store, staging, job, files)
				if errors.Is(err, errMagnetDirectUnsupported) {
					return false, nil
				}
				if err != nil {
					return false, err
				}
				q.mu.Lock()
				defer q.mu.Unlock()
				linked, job.FilesVisible, job.Result = true, true, item
				if err := q.save(); err != nil {
					return false, magnetTransferInterruption("无法保存任务状态")
				}
				return true, ctx.Err()
			}
		}
		if err := q.run(ctx, uri, stage, func(sample magnetProgress) {
			q.mu.Lock()
			defer q.mu.Unlock()
			if ctx.Err() != nil {
				return
			}
			job.metadataConnections = sample.metadataConnections
			job.transferConnections = sample.transferConnections
			job.downloadBytesPerSecond = sample.downloadBytesPerSecond
			if sample.metadataConnections == nil {
				job.Completed, job.Total = sample.completed, sample.total
				if learnName && len(sample.name) <= 512 && dataFilenameAllowed(sample.name) {
					learnName = false
					if job.Name != sample.name {
						job.Name = sample.name
						if err := q.save(); err != nil {
							slog.Warn("could not persist magnet download name", "id", job.ID)
						}
					}
				}
			}
		}, prepare); err != nil {
			return err
		}
		r, err := s.magnetRequest(ctx, job)
		if err != nil {
			return err
		}
		q.mu.Lock()
		if ctx.Err() != nil {
			q.mu.Unlock()
			return ctx.Err()
		}
		job.Publishing = true
		err = q.save()
		q.mu.Unlock()
		if err != nil {
			// The worker has verified all the bytes. Direct files are already
			// in place, so a catalog write failure can be retried safely.
			if linked {
				return magnetTransferInterruption("无法保存任务状态")
			}
			return errors.New("无法保存任务状态")
		}
		if linked {
			result, err = s.finishDirectMagnet(ctx, r, q.store, staging, job)
		} else {
			result, err = s.importMagnet(ctx, r, job.Dir, stage)
		}
		return err
	}()
	// Moving an album file can interrupt either preparation or final verification.
	// Both are replayable against the private checkpoint without a second import.
	var interrupted magnetTransferInterruption
	outputChanged := errors.Is(err, errMagnetOutputChanged)
	keepPartial := (outputChanged || errors.As(err, &interrupted)) && hasMagnetCheckpoint(q.store, job.ID, job.Hash)
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.active, job)
	job.metadataConnections = nil
	job.transferConnections = nil
	job.downloadBytesPerSecond = nil
	// A pause or tracker update was persisted before stopping the worker. Its
	// staged files belong to the next run, even if no pieces were received yet.
	if job.Status == "paused" || job.Status == "waiting" {
		q.notify()
		return
	}
	if job.Status != "cancelled" && q.ctx.Err() != nil && (!job.Publishing || linked) {
		job.Status = "waiting"
		// The waiting record and partial payload survive a normal server restart.
		return
	}
	if job.Status != "cancelled" {
		if err != nil {
			job.Status, job.Error = "failed", err.Error()
			job.HasPartial = keepPartial
			if outputChanged && keepPartial {
				job.Error += "，请将原文件或文件夹放回原位置后继续下载"
			}
		} else {
			job.Status, job.Result = "done", result
			if result != nil {
				job.Name = path.Base(result.Path)
			}
		}
	}
	// Keep the original trackers private and available for a user-initiated retry.
	// A publication failure can leave an uncertain outcome and should be inspected first.
	if job.Status != "failed" || (job.Publishing && !keepPartial) {
		job.URI = ""
	}
	if job.Status != "done" && !job.HasPartial {
		job.FilesVisible, job.Result = false, nil
	}
	job.Publishing = false
	if err := q.save(); err != nil {
		q.unsavedOutcome = true
		slog.Error("could not persist magnet download outcome", "id", job.ID)
		return
	}
	if !job.HasPartial {
		q.removeStage(s, job)
	}
}

func (s *Server) handleMagnet(w http.ResponseWriter, r *http.Request, action string, p Params) {
	status, result := s.magnetAction(r, action, p)
	writeJSON(w, status, result)
}

func magnetError(status int, message string) (int, map[string]any) {
	return status, map[string]any{"success": false, "error": message}
}

// The next run can use the same stage only after the current runner exits.
// Commit the user's intent before sending a signal or waking another worker.
func (q *magnetQueue) changeTransfer(job *magnetRecord, status, uri string) error {
	oldStatus, oldURI := job.Status, job.URI
	job.Status, job.URI = status, uri
	if err := q.save(); err != nil {
		job.Status, job.URI = oldStatus, oldURI
		return err
	}
	if cancel := q.active[job]; cancel != nil {
		cancel()
	}
	if status == "waiting" {
		q.notify()
	}
	return nil
}

func (q *magnetQueue) togglePause(job *magnetRecord, pause bool) (int, map[string]any) {
	switch job.Status {
	case "waiting", "downloading", "paused":
	default:
		return magnetError(409, "任务状态已变更，请刷新后再试")
	}
	if job.Publishing {
		return magnetError(409, "文件正在保存到相册")
	}
	if pause != (job.Status == "paused") {
		status := "waiting"
		if pause {
			status = "paused"
		}
		if err := q.changeTransfer(job, status, job.URI); err != nil {
			return magnetError(500, "无法保存下载任务")
		}
	}
	return 200, map[string]any{"success": true, "task": q.publicTask(job)}
}

// Both links have been normalized by parseMagnet. Preserve the original name
// and tracker order, including any private tracker credentials.
func mergeMagnetTrackers(original, incoming string) (string, int, error) {
	if original == incoming {
		return original, 0, nil
	}
	current, err := url.ParseQuery(strings.TrimPrefix(original, "magnet:?"))
	if err != nil {
		return "", 0, errors.New("无法读取原任务的磁力链接")
	}
	next, err := url.ParseQuery(strings.TrimPrefix(incoming, "magnet:?"))
	if err != nil {
		return "", 0, errors.New("无法读取磁力链接")
	}
	added := 0
	seen := make(map[string]bool, len(current["tr"]))
	for _, tracker := range current["tr"] {
		seen[tracker] = true
	}
	for _, tracker := range next["tr"] {
		if !seen[tracker] {
			current.Add("tr", tracker)
			seen[tracker] = true
			added++
		}
	}
	if added == 0 {
		return original, 0, nil
	}
	merged := "magnet:?" + current.Encode()
	if len(merged) > maxMagnetLinkBytes {
		return "", 0, errors.New("补充 Tracker 后磁力链接过长")
	}
	return merged, added, nil
}

func (q *magnetQueue) updateTrackers(job *magnetRecord, uri string) (int, map[string]any) {
	added := 0
	if !job.Publishing {
		merged, n, err := mergeMagnetTrackers(job.URI, uri)
		if err != nil {
			return magnetError(400, err.Error())
		}
		added = n
		if added > 0 {
			status := job.Status
			if status == "downloading" {
				status = "waiting"
			}
			if err := q.changeTransfer(job, status, merged); err != nil {
				return magnetError(500, "无法保存下载任务")
			}
		}
	}
	return 200, map[string]any{"success": true, "task": q.publicTask(job), "already_exists": true, "trackers_added": added}
}

func (s *Server) magnetAction(r *http.Request, action string, p Params) (int, map[string]any) {
	q := s.magnets
	owner := state(r).Username
	q.mu.Lock()
	defer q.mu.Unlock()
	switch action {
	case "magnet_list":
		tasks := []publicMagnetTask{}
		for i := len(q.records) - 1; i >= 0; i-- {
			if job := q.records[i]; job.Owner == owner && job.Library == s.root.Name() {
				tasks = append(tasks, q.publicTask(job))
			}
		}
		return 200, map[string]any{"success": true, "tasks": tasks}
	case "magnet_add", "magnet_retry":
		raw, target := p.String("magnet"), p.String("dir")
		retryIndex := -1
		if action == "magnet_retry" {
			for i, job := range q.records {
				if job.ID == p.String("id") && job.Owner == owner && job.Library == s.root.Name() {
					retryIndex = i
					break
				}
			}
			if retryIndex == -1 {
				return magnetError(404, "找不到下载任务")
			}
			job := q.records[retryIndex]
			if job.Status == "waiting" || job.Status == "downloading" {
				return 200, map[string]any{"success": true, "task": q.publicTask(job)}
			}
			if job.Status != "failed" || job.URI == "" {
				return magnetError(409, "该任务无法重试")
			}
			raw, target = job.URI, job.Dir
		}
		uri, hash, name, err := parseMagnet(raw)
		if err != nil {
			return magnetError(400, err.Error())
		}
		dir, err := s.path(r, target)
		if err != nil {
			return magnetError(400, "目标相册不可用")
		}
		info, err := s.fs(r).Stat(dir)
		if err != nil || !info.IsDir() {
			return magnetError(400, "目标相册不存在")
		}
		dir = publicPath(dir)
		for i, job := range q.records {
			if job.Owner != owner || job.Library != s.root.Name() || job.Hash != hash || job.Dir != dir {
				continue
			}
			switch job.Status {
			case "waiting", "downloading", "paused":
				return q.updateTrackers(job, uri)
			case "failed":
				if action == "magnet_add" && job.HasPartial && job.URI != "" {
					retryIndex = i // Prefer the newest checkpoint if an older version created duplicates.
				}
			}
		}
		resumed := retryIndex >= 0 && action == "magnet_add"
		trackersAdded := 0
		if resumed {
			uri, trackersAdded, err = mergeMagnetTrackers(q.records[retryIndex].URI, uri)
			if err != nil {
				return magnetError(400, err.Error())
			}
		}
		records := append([]*magnetRecord(nil), q.records...)
		id := randomID()
		if retryIndex >= 0 {
			id = records[retryIndex].ID
			records = append(records[:retryIndex], records[retryIndex+1:]...)
		} else if len(records) >= magnetHistorySize {
			for i, old := range records {
				if q.removableRecord(old) {
					if err := q.discardStage(s, old); err != nil {
						return magnetError(500, "无法清理旧任务的临时文件")
					}
					records = append(records[:i], records[i+1:]...)
					break
				}
			}
		}
		if len(records) >= magnetHistorySize {
			return magnetError(429, "下载队列已满，请等待任务完成，或清除不需要的未完成文件")
		}
		job := &magnetRecord{magnetTask: magnetTask{ID: id, Name: name, Dir: dir, Status: "waiting"}, URI: uri, Hash: hash, Owner: owner, Library: s.root.Name(), Direct: true}
		if retryIndex >= 0 {
			old := q.records[retryIndex]
			if old.Name != "" {
				job.Name = old.Name
			}
			if old.HasPartial {
				if old.Hash != hash {
					return magnetError(409, "下载记录与磁力链接不匹配")
				}
				job.Completed, job.Total = old.Completed, old.Total
				job.Direct, job.Result, job.FilesVisible = old.Direct, old.Result, old.FilesVisible
			} else if err := q.discardStage(s, old); err != nil {
				return magnetError(500, "无法清理旧任务的临时文件")
			}
		}
		previous := q.records
		q.records = append(records, job)
		if err := q.save(); err != nil {
			q.records = previous
			return magnetError(500, "无法保存下载任务")
		}
		q.notify()
		result := map[string]any{"success": true, "task": q.publicTask(job)}
		if resumed {
			result["resumed"], result["trackers_added"] = true, trackersAdded
		}
		return 200, result
	case "magnet_cancel", "magnet_delete", "magnet_pause", "magnet_resume":
		for i, job := range q.records {
			if job.ID != p.String("id") || job.Owner != owner || job.Library != s.root.Name() {
				continue
			}
			if action == "magnet_pause" || action == "magnet_resume" {
				return q.togglePause(job, action == "magnet_pause")
			}
			if action == "magnet_delete" {
				if job.HasPartial {
					return magnetError(409, "请先清除未完成文件，再移除记录")
				}
				if !q.removableRecord(job) {
					return magnetError(409, "请在任务结束后移除记录")
				}
				if err := q.discardStage(s, job); err != nil {
					return magnetError(500, "无法清理任务的临时文件")
				}
				previous := q.records
				q.records = slices.Delete(slices.Clone(previous), i, i+1)
				if err := q.save(); err != nil {
					q.records = previous
					return magnetError(500, "无法删除任务记录")
				}
				return 200, map[string]any{"success": true}
			}
			if boolValue(p["partial_only"]) {
				if job.Status != "failed" || !job.HasPartial {
					return magnetError(409, "任务状态已变更，请刷新后再试")
				}
				if err := q.discardStage(s, job); err != nil {
					return magnetError(500, "无法清理未完成文件")
				}
				job.HasPartial, job.Completed, job.Total = false, 0, 0
				if err := q.save(); err != nil {
					return magnetError(500, "无法保存任务状态")
				}
				return 200, map[string]any{"success": true}
			}
			if job.Publishing {
				return magnetError(409, "文件正在保存到相册")
			}
			if job.Status == "waiting" || job.Status == "downloading" || job.Status == "paused" {
				previous, link := job.Status, job.URI
				job.Status, job.URI = "cancelled", ""
				if err := q.save(); err != nil {
					job.Status, job.URI = previous, link
					return magnetError(500, "无法保存取消状态")
				}
				if cancel := q.active[job]; cancel != nil {
					cancel()
				} else {
					q.removeStage(s, job)
				}
			}
			return 200, map[string]any{"success": true}
		}
		return magnetError(404, "找不到下载任务")
	}
	return magnetError(400, "无效的磁力下载操作")
}
