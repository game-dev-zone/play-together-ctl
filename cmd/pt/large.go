package main

// 大型遊戲：打包前先向平台問實際的容量上限、分段上傳（可以中斷後續傳）、大型素材依內容雜湊去重。
// 整個流程都用串流處理，不把遊戲讀進記憶體。

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// assetsConfig 是 playtogether.json 的 assets：大型素材和程式分開上傳，沒有變更的素材不用再傳。
type assetsConfig struct {
	Enabled bool   `json:"enabled"`
	Dir     string `json:"dir"`               // 素材資料夾，相對於上傳的資料夾（web）
	Hosting string `json:"hosting,omitempty"` // 只有 playtogether
	// 以下是平台固定提供的行為，寫出來方便閱讀；不能關閉
	Delivery          string `json:"delivery,omitempty"` // 只有 cdn
	RangeRequests     *bool  `json:"rangeRequests,omitempty"`
	IncrementalUpload *bool  `json:"incrementalUpload,omitempty"`
	// 遊戲依場景、關卡、角色需要時才載入素材（首次開啟不下載全部）
	LazyLoading bool `json:"lazyLoading,omitempty"`
}

var assetDirPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}(/[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}){0,3}$`)

// assetDir 回傳素材資料夾；沒有開啟時是空字串。
func (p *project) assetDir() string {
	if p == nil || p.Assets == nil || !p.Assets.Enabled {
		return ""
	}
	return strings.Trim(p.Assets.Dir, "/")
}

func checkAssets(p *project, webDir string, add func(level, format string, a ...any)) {
	if p == nil || p.Assets == nil || !p.Assets.Enabled {
		return
	}
	a := p.Assets
	if !assetDirPattern.MatchString(p.assetDir()) {
		add(levelSchema, "playtogether.json 的 assets.dir 要是上傳資料夾裡的子資料夾（英數、-、_、.），例如 assets")
	} else if st, err := os.Stat(filepath.Join(webDir, filepath.FromSlash(p.assetDir()))); err != nil || !st.IsDir() {
		add(levelBuild, "找不到素材資料夾 %s（playtogether.json 的 assets.dir 相對於上傳的資料夾）", p.assetDir())
	}
	if a.Hosting != "" && a.Hosting != "playtogether" {
		add(levelSchema, "playtogether.json 的 assets.hosting 只能是 playtogether")
	}
	if a.Delivery != "" && a.Delivery != "cdn" {
		add(levelSchema, "playtogether.json 的 assets.delivery 只能是 cdn")
	}
	if (a.RangeRequests != nil && !*a.RangeRequests) || (a.IncrementalUpload != nil && !*a.IncrementalUpload) {
		add(levelWarn, "assets 的 rangeRequests、incrementalUpload 是平台固定提供的，不能關閉")
	}
	if !a.LazyLoading {
		add(levelWarn, "assets.lazyLoading 不是 true：大型素材要在玩家需要時才載入，不能在首次開啟時全部下載")
	}
}

// ---------- 平台的容量上限 ----------

type sizeLimits struct {
	MaxZipBytes       int64  `json:"maxZipBytes"`
	MaxTotalBytes     int64  `json:"maxTotalBytes"`
	MaxFileBytes      int64  `json:"maxFileBytes"`
	MaxFiles          int    `json:"maxFiles"`
	MaxDepth          int    `json:"maxDepth"`
	Large             bool   `json:"large"`
	StorageQuotaBytes int64  `json:"storageQuotaBytes"`
	GameStorageBytes  *int64 `json:"gameStorageBytes"`
	TeamTrafficBytes  *int64 `json:"teamTrafficBytes"`
	GameTrafficBytes  *int64 `json:"gameTrafficBytes"`
}

type platformLimits struct {
	GameID string     `json:"gameId"`
	Limits sizeLimits `json:"limits"`
	Usage  struct {
		TeamStorageBytes int64 `json:"teamStorageBytes"`
		GameStorageBytes int64 `json:"gameStorageBytes"`
		GameTrafficBytes int64 `json:"gameTrafficBytes"`
		TeamTrafficBytes int64 `json:"teamTrafficBytes"`
	} `json:"usage"`
	MaxPathBytes int      `json:"maxPathBytes"`
	Extensions   []string `json:"extensions"`
}

// generalLimits：平台的一般上限（離線檢查，或平台還沒有 /v1/dev/limits 時使用）。
var generalLimits = sizeLimits{MaxZipBytes: 200 << 20, MaxTotalBytes: 500 << 20, MaxFileBytes: 200 << 20, MaxFiles: 5000, MaxDepth: 12}

// fetchLimits 讀這款遊戲實際的上限。舊版平台沒有這個端點時回 nil（不是錯誤）。
func fetchLimits(c client) (*platformLimits, error) {
	var l platformLimits
	err := c.signed("GET", "/v1/dev/limits", nil, &l)
	var ae *apiError
	if errors.As(err, &ae) && ae.status == http.StatusNotFound && ae.code != "hosting_disabled" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

func size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	default:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
}

// ---------- 掃描上傳資料夾 ----------

type webFile struct {
	path  string // 本機路徑
	rel   string // 相對路徑（以 / 分隔）
	size  int64
	asset bool // 屬於大型素材：依內容雜湊另外上傳，不放進 ZIP
}

// scanWeb 列出要上傳的檔案（依路徑排序）：隱藏檔略過、符號連結直接停止。
// 空的素材檔放進 ZIP（內容雜湊上傳不收空檔案；放在哪裡對遊戲沒有差別）。
func scanWeb(dir, assetDir string, onSkip func(string)) ([]webFile, error) {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%s 不是資料夾", dir)
	}
	var out []webFile
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != dir && strings.HasPrefix(d.Name(), ".") {
			onSkip(p)
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s 是符號連結，平台不接受；請改成實際檔案", p)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		out = append(out, webFile{path: p, rel: rel, size: st.Size(), asset: assetDir != "" && st.Size() > 0 && strings.HasPrefix(rel, assetDir+"/")})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].rel < out[j].rel })
	return out, err
}

func sumFiles(files []webFile) (program, assets int64) {
	for _, f := range files {
		if f.asset {
			assets += f.size
		} else {
			program += f.size
		}
	}
	return program, assets
}

// checkSizes 對照上限列出超出的項目與具體檔案（打包前就知道，不用等上傳完）。
func checkSizes(files []webFile, l *platformLimits) []string {
	lim, exts, maxPath := generalLimits, []string(nil), 200
	if l != nil {
		lim, exts, maxPath = l.Limits, l.Extensions, l.MaxPathBytes
	}
	var out, badExt []string
	program, assets := sumFiles(files)
	if len(files) > lim.MaxFiles {
		out = append(out, fmt.Sprintf("檔案太多：%d 個，上限 %d", len(files), lim.MaxFiles))
	}
	if program+assets > lim.MaxTotalBytes {
		out = append(out, fmt.Sprintf("解壓後總容量 %s，上限 %s", size(program+assets), size(lim.MaxTotalBytes)))
	}
	shown := 0
	each := func(format string, a ...any) {
		if shown++; shown <= 20 {
			out = append(out, fmt.Sprintf(format, a...))
		}
	}
	for _, f := range files {
		if f.size > lim.MaxFileBytes {
			each("檔案太大：%s（%s，單檔上限 %s）", f.rel, size(f.size), size(lim.MaxFileBytes))
		}
		if n := strings.Count(f.rel, "/") + 1; n > lim.MaxDepth {
			each("目錄太深：%s（%d 層，上限 %d）", f.rel, n, lim.MaxDepth)
		}
		if maxPath > 0 && len(f.rel) > maxPath {
			each("路徑太長：%s（%d 位元組，上限 %d）", f.rel, len(f.rel), maxPath)
		}
		if exts != nil && !slices.Contains(exts, strings.ToLower(path.Ext(f.rel))) {
			badExt = append(badExt, f.rel)
		}
	}
	if shown > 20 {
		out = append(out, fmt.Sprintf("……還有 %d 個檔案超出限制", shown-20))
	}
	if len(badExt) > 0 {
		out = append(out, fmt.Sprintf("平台不接受的檔案類型（%d 個）：%s（自訂的二進位資源可以用 .bin）", len(badExt), strings.Join(badExt[:min(10, len(badExt))], "、")))
	}
	if l != nil && len(out) > 0 && !lim.Large && program+assets > generalLimits.MaxTotalBytes {
		out = append(out, "這款遊戲還沒有開通大型遊戲：請聯絡玩聚開通（pt limits 看目前的上限）")
	}
	return out
}

// 已經壓縮過的格式：再壓縮只會花時間（幾 GB 的素材差很多）
var storedExt = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true, ".mp3": true, ".ogg": true, ".m4a": true,
	".woff": true, ".woff2": true, ".ktx2": true, ".basis": true}

// estimateZip 估計壓縮後的大小：每個檔案取最多 64 KB 試壓（檔案很多時平均抽樣 400 個）。
func estimateZip(files []webFile) int64 {
	var sampledIn, sampledOut, total, stored int64
	step := max(1, len(files)/400)
	for i, f := range files {
		if f.asset {
			continue
		}
		if storedExt[strings.ToLower(path.Ext(f.rel))] {
			stored += f.size
			continue
		}
		total += f.size
		if i%step != 0 && f.size < 16<<20 { // 大檔案一律抽樣
			continue
		}
		fh, err := os.Open(f.path)
		if err != nil {
			continue
		}
		var n countWriter
		w, _ := flate.NewWriter(&n, flate.DefaultCompression)
		if f.size > 128<<10 {
			_, _ = fh.Seek(f.size/2, io.SeekStart)
		}
		in, _ := io.Copy(w, io.LimitReader(fh, 64<<10))
		_ = w.Close()
		fh.Close()
		if in > 0 { // 依檔案大小加權
			sampledIn += f.size
			sampledOut += int64(float64(f.size) * float64(n) / float64(in))
		}
	}
	if sampledIn == 0 {
		return total + stored
	}
	return stored + int64(float64(total)*float64(sampledOut)/float64(sampledIn))
}

// incompressible：大檔案取中間 64 KB 試壓，壓不動（省不到 3%）的直接存放。只看內容，結果固定（續傳需要）。
func incompressible(f webFile) bool {
	if f.size < 1<<20 {
		return false
	}
	fh, err := os.Open(f.path)
	if err != nil {
		return false
	}
	defer fh.Close()
	buf := make([]byte, 64<<10)
	if _, err := fh.ReadAt(buf, f.size/2); err != nil {
		return false
	}
	var n countWriter
	w, _ := flate.NewWriter(&n, flate.DefaultCompression)
	_, _ = w.Write(buf)
	_ = w.Close()
	return int(n) > len(buf)*97/100
}

// removeOnInterrupt：按 Ctrl-C 中斷時刪掉暫存的 ZIP（大型遊戲一份就好幾 GB）；重新執行會產生相同的 ZIP 再續傳。
func removeOnInterrupt(name string) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-ch
		fmt.Fprintln(os.Stderr, "\n已中斷。已經傳完的部分平台會保留（遊戲 1 天、素材 7 天）：重新執行同一個指令會接著傳")
		os.Remove(name) // 緊接著結束：其他工作來不及因為檔案不見而印出錯誤
		os.Exit(130)
	}()
}

// cleanStaleZips 刪掉一天以前、當機或強制結束留下的暫存 ZIP（檔名是 pt 自己的格式）。
func cleanStaleZips() {
	old, _ := filepath.Glob(filepath.Join(os.TempDir(), "pt-upload-*.zip"))
	for _, p := range old {
		if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() && time.Since(st.ModTime()) > 24*time.Hour {
			os.Remove(p)
		}
	}
}

type countWriter int64

func (c *countWriter) Write(p []byte) (int, error) { *c += countWriter(len(p)); return len(p), nil }

// zipFiles 把（不是素材的）檔案打包到暫存檔：邊壓縮邊寫入磁碟、邊算雜湊；超過 4 GB 時自動使用 ZIP64。
// 相同的內容一定產生相同的 ZIP（固定排序與時間），上傳中斷後重新執行才接得上。
func zipFiles(files []webFile, pr *progress) (name, sum string, n int64, count int, err error) {
	cleanStaleZips()
	out, err := os.CreateTemp("", "pt-upload-*.zip")
	if err != nil {
		return "", "", 0, 0, err
	}
	removeOnInterrupt(out.Name())
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(out.Name())
		}
	}()
	h := sha256.New()
	var written countWriter
	zw := zip.NewWriter(io.MultiWriter(out, h, &written))
	stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, f := range files {
		if f.asset {
			continue
		}
		method := zip.Deflate
		if storedExt[strings.ToLower(path.Ext(f.rel))] || incompressible(f) {
			method = zip.Store
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: f.rel, Method: method, Modified: stamp})
		if err != nil {
			return "", "", 0, 0, err
		}
		fh, err := os.Open(f.path)
		if err != nil {
			return "", "", 0, 0, err
		}
		_, err = io.Copy(w, io.TeeReader(fh, pr))
		fh.Close()
		if err != nil {
			return "", "", 0, 0, fmt.Errorf("打包 %s：%w", f.rel, err)
		}
		count++
	}
	if err := zw.Close(); err != nil {
		return "", "", 0, 0, err
	}
	return out.Name(), hex.EncodeToString(h.Sum(nil)), int64(written), count, nil
}

// ---------- 進度 ----------

// progress 顯示進度、速度、剩餘時間；不是終端機時每 10% 印一行。
type progress struct {
	label string
	total int64
	done  atomic.Int64
	start time.Time
	stop  chan struct{}
	wg    sync.WaitGroup
}

func startProgress(label string, total int64) *progress {
	pr := &progress{label: label, total: total, start: time.Now(), stop: make(chan struct{})}
	tty := interactive() && !ciEnv()
	pr.wg.Add(1)
	go func() {
		defer pr.wg.Done()
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		next := int64(10)
		for {
			select {
			case <-pr.stop:
				if tty {
					fmt.Printf("\r\033[K%s\n", pr.line())
				} else {
					fmt.Println(pr.line())
				}
				return
			case <-tick.C:
				if tty {
					fmt.Printf("\r\033[K%s", pr.line())
				} else if pct := pr.percent(); pct >= next && pct < 100 {
					fmt.Println(pr.line())
					next = pct/10*10 + 10
				}
			}
		}
	}()
	return pr
}

func (p *progress) Write(b []byte) (int, error) { p.done.Add(int64(len(b))); return len(b), nil }

func (p *progress) percent() int64 {
	if p.total <= 0 {
		return 100
	}
	return min(100, p.done.Load()*100/p.total)
}

func (p *progress) line() string {
	done, el := p.done.Load(), time.Since(p.start)
	s := fmt.Sprintf("%s %3d%%（%s／%s）", p.label, p.percent(), size(done), size(p.total))
	if el > time.Second && done > 0 {
		speed := float64(done) / el.Seconds()
		s += fmt.Sprintf("　%s/s", size(int64(speed)))
		if left := p.total - done; left > 0 {
			s += "　剩餘 " + (time.Duration(float64(left)/speed) * time.Second).Round(time.Second).String()
		}
	}
	return s
}

func (p *progress) finish() { close(p.stop); p.wg.Wait() }

// ---------- 分段上傳 ----------

// localObject 是一個要上傳的檔案（檔案或記憶體裡的內容）。
type localObject struct {
	Kind   string `json:"kind"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	path   string
	data   []byte
}

type remoteObject struct {
	Kind     string `json:"kind"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
	ID       string `json:"id"`
	Status   string `json:"status"`
	PartSize int64  `json:"partSize"`
	Missing  []int  `json:"missing"`
}

const (
	uploadWorkers = 6
	partAttempts  = 7
)

type partJob struct {
	token string
	o     localObject
	r     remoteObject
	n     int
}

func (j partJob) length() int64 { return min(j.r.PartSize, j.r.Size-int64(j.n)*j.r.PartSize) }

// pushObjects 登記並上傳平台還沒有的部分：已經有的跳過，上次傳到一半的接著傳。
func (c client) pushObjects(label string, objs []localObject) error {
	byKey := map[string]localObject{}
	var unique []localObject
	for _, o := range objs {
		if _, dup := byKey[o.Kind+o.SHA256]; !dup {
			byKey[o.Kind+o.SHA256] = o
			unique = append(unique, o)
		}
	}
	var total, missing int64
	var jobs []partJob
	for batch := range slices.Chunk(unique, 1000) {
		var reg struct {
			Token   string         `json:"token"`
			Objects []remoteObject `json:"objects"`
		}
		if err := c.signed("POST", "/v1/dev/objects", map[string]any{"objects": batch}, &reg); err != nil {
			return err
		}
		for _, r := range reg.Objects {
			o, ok := byKey[r.Kind+r.SHA256]
			if !ok || r.PartSize <= 0 || r.PartSize > 100<<20 || r.Size != o.Size {
				return errors.New("平台回傳的登記資料不正確")
			}
			total += r.Size
			for _, n := range r.Missing {
				j := partJob{reg.Token, o, r, n}
				if n < 0 || j.length() <= 0 {
					return errors.New("平台回傳的分段編號不正確")
				}
				jobs = append(jobs, j)
				missing += j.length()
			}
		}
	}
	if missing < total {
		fmt.Printf("%s：平台已經有 %s，不用重傳\n", label, size(total-missing))
	}
	if len(jobs) == 0 {
		return nil
	}
	pr := startProgress("上傳"+label, missing)
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	queue := make(chan partJob)
	var wg sync.WaitGroup
	for range min(uploadWorkers, len(jobs)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range queue {
				if err := c.putPart(ctx, j); err != nil {
					cancel(err)
					return
				}
				pr.done.Add(j.length())
			}
		}()
	}
feed:
	for _, j := range jobs {
		select {
		case queue <- j:
		case <-ctx.Done():
			break feed
		}
	}
	close(queue)
	wg.Wait()
	pr.finish()
	if err := context.Cause(ctx); err != nil {
		return fmt.Errorf("上傳中斷：%w\n已經傳完的部分平台會保留（遊戲 1 天、素材 7 天）：重新執行同一個指令會接著傳", err)
	}
	return nil
}

// putPart 上傳一段；網路錯誤、伺服器忙碌時等一下再試（1、2、4……最多 30 秒）。
func (c client) putPart(ctx context.Context, j partJob) error {
	buf := make([]byte, j.length())
	if j.o.data != nil {
		copy(buf, j.o.data[int64(j.n)*j.r.PartSize:])
	} else {
		f, err := os.Open(j.o.path)
		if err != nil {
			return err
		}
		_, err = f.ReadAt(buf, int64(j.n)*j.r.PartSize)
		f.Close()
		if err != nil {
			return fmt.Errorf("讀取 %s（上傳期間檔案被改過？）：%w", j.o.path, err)
		}
	}
	sum := sha256.Sum256(buf)
	var last error
	for try := range partAttempts {
		if try > 0 {
			select {
			case <-ctx.Done():
				return context.Cause(ctx)
			case <-time.After(min(time.Second<<(try-1), 30*time.Second)):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, fmt.Sprintf("%s/v1/dev/objects/%s/parts/%d", c.base, url.PathEscape(j.r.ID), j.n), bytes.NewReader(buf))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+j.token)
		req.Header.Set("X-PT-Part-SHA256", hex.EncodeToString(sum[:]))
		req.Header.Set("Content-Type", "application/octet-stream")
		if last = doJSON(req, nil); last == nil {
			return nil
		}
		var ae *apiError
		if errors.As(last, &ae) && ae.status < 500 && ae.status != http.StatusRequestTimeout && ae.status != http.StatusTooManyRequests &&
			ae.code != "upload_interrupted" && ae.code != "sha256_mismatch" {
			return last // 重試也不會成功
		}
		if ae != nil && ae.code == "storage_full" {
			return last
		}
	}
	return last
}

// hashAssets 平行計算素材的雜湊。
func hashAssets(files []webFile) ([]localObject, error) {
	var list []webFile
	var total int64
	for _, f := range files {
		if f.asset {
			list = append(list, f)
			total += f.size
		}
	}
	if len(list) == 0 {
		return nil, nil
	}
	pr := startProgress("計算素材雜湊", total)
	defer pr.finish()
	out := make([]localObject, len(list))
	errs := make([]error, len(list))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(8, runtime.NumCPU()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(list) {
					return
				}
				out[i], errs[i] = hashFile(list[i], pr)
			}
		}()
	}
	wg.Wait()
	return out, errors.Join(errs...)
}

func hashFile(f webFile, pr io.Writer) (localObject, error) {
	fh, err := os.Open(f.path)
	if err != nil {
		return localObject{}, err
	}
	defer fh.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(h, pr), fh)
	if err == nil && n != f.size {
		err = fmt.Errorf("%s 在計算期間被改過，請重新執行", f.rel)
	}
	return localObject{Kind: "asset", SHA256: hex.EncodeToString(h.Sum(nil)), Size: f.size, path: f.path}, err
}

// assetManifest 產生素材清單（依路徑排序；內容相同時雜湊相同）。objs 的順序和 files 裡的素材相同。
func assetManifest(files []webFile, objs []localObject) (localObject, error) {
	type entry struct {
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
		Size   int64  `json:"size"`
	}
	list := make([]entry, 0, len(objs))
	for _, f := range files {
		if f.asset {
			o := objs[len(list)]
			list = append(list, entry{f.rel, o.SHA256, o.Size})
		}
	}
	raw, err := json.Marshal(map[string]any{"files": list})
	return localObject{Kind: "manifest", SHA256: sha(raw), Size: int64(len(raw)), data: raw}, err
}

// checkCapacity 是 pt check 的容量檢查：設定了上傳金鑰時問平台這款遊戲的實際上限（-local 不連網），
// 查不到時用一般上限、只提醒。
func checkCapacity(p *project, webDir string, local bool) []finding {
	files, err := scanWeb(webDir, p.assetDir(), func(string) {})
	if err != nil {
		return nil // 資料夾的問題由 checkProject 回報
	}
	var lim *platformLimits
	level, note := levelWarn, "（用一般遊戲的上限判斷；實際上限用 pt limits 查）"
	if !local && p != nil && p.UploadKeyID != "" {
		if _, c, err := projectClient(); err == nil {
			if lim, err = fetchLimits(c); err != nil {
				lim, note = nil, "（連不到平台，用一般遊戲的上限判斷）"
			}
		}
	}
	if lim != nil {
		level, note = levelBuild, ""
	}
	var out []finding
	for _, s := range checkSizes(files, lim) {
		out = append(out, finding{level, s + note})
	}
	return out
}
