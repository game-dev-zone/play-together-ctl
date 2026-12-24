package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestScanZipDeterministic(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"index.html": "x", "b.js": strings.Repeat("a", 9000), "assets/m.bin": "model", "assets/empty.bin": "", ".DS_Store": "x"})
	files, err := scanWeb(dir, "assets", func(string) {})
	if err != nil || len(files) != 4 {
		t.Fatalf("掃描：%v %v", files, err)
	}
	var sums []string
	for range 2 {
		pr := startProgress("打包", 1)
		name, sum, n, count, err := zipFiles(files, pr)
		pr.finish()
		if err != nil {
			t.Fatal(err)
		}
		defer os.Remove(name)
		st, _ := os.Stat(name)
		if count != 3 || st.Size() != n { // 空的素材檔放進 ZIP
			t.Fatalf("檔案數 %d、大小 %d", count, n)
		}
		sums = append(sums, sum)
	}
	if sums[0] != sums[1] {
		t.Fatal("相同的內容要產生相同的 ZIP，才能續傳")
	}
	if err := os.Symlink("index.html", filepath.Join(dir, "link.html")); err != nil {
		t.Skip(err)
	}
	if _, err := scanWeb(dir, "", func(string) {}); err == nil {
		t.Fatal("符號連結要停止")
	}
}

func TestCheckSizes(t *testing.T) {
	files := []webFile{{rel: "big.bin", size: 300 << 20}, {rel: strings.Repeat("d/", 12) + "x.js", size: 1}, {rel: "tool.exe", size: 1}, {rel: "more.bin", size: 300 << 20}}
	l := &platformLimits{Limits: generalLimits, MaxPathBytes: 200, Extensions: []string{".js", ".bin"}}
	got := strings.Join(checkSizes(files, l), "\n")
	for _, want := range []string{"big.bin", "more.bin", "目錄太深", "tool.exe", "解壓後總容量", "還沒有開通"} {
		if !strings.Contains(got, want) {
			t.Errorf("要列出「%s」：\n%s", want, got)
		}
	}
	l.Limits = sizeLimits{MaxZipBytes: 10 << 30, MaxTotalBytes: 20 << 30, MaxFileBytes: 2 << 30, MaxFiles: 50000, MaxDepth: 32, Large: true}
	l.Extensions = append(l.Extensions, ".exe")
	if got := checkSizes(files, l); len(got) != 0 {
		t.Errorf("大型上限內不應該有問題：%v", got)
	}
}

// fakeObjects 模擬平台的分段上傳：partSize 位元組一段；failFirst 是每段第一次要失敗的次數。
type fakeObjects struct {
	mu       sync.Mutex
	parts    map[string]map[int][]byte
	fail     map[string]int
	puts     int
	dieAfter int // 收到這麼多段之後一律回 403（模擬中斷）；0 表示不中斷
}

const fakePart = 10

func (f *fakeObjects) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reply := func(st int, v any) { w.WriteHeader(st); _ = json.NewEncoder(w).Encode(v) }
	if r.URL.Path == "/v1/dev/objects" {
		var in struct{ Objects []localObject }
		_ = json.NewDecoder(r.Body).Decode(&in)
		var out []remoteObject
		for _, o := range in.Objects {
			ro := remoteObject{Kind: o.Kind, SHA256: o.SHA256, Size: o.Size, ID: o.SHA256, PartSize: fakePart, Missing: []int{}}
			for n := range int((o.Size + fakePart - 1) / fakePart) {
				if _, ok := f.parts[o.SHA256][n]; !ok {
					ro.Missing = append(ro.Missing, n)
				}
			}
			out = append(out, ro)
		}
		reply(200, map[string]any{"token": "tok", "objects": out})
		return
	}
	var id string
	var n int
	_, _ = fmt.Sscanf(strings.ReplaceAll(r.URL.Path, "/", " "), " v1 dev objects %s parts %d", &id, &n)
	body, _ := io.ReadAll(r.Body)
	if f.dieAfter > 0 && f.puts >= f.dieAfter {
		reply(403, map[string]string{"error": "x"})
		return
	}
	if k := r.URL.Path; f.fail[k] > 0 {
		f.fail[k]--
		reply(503, map[string]string{"error": "busy"})
		return
	}
	if r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get("X-PT-Part-SHA256") != sha(body) {
		reply(400, map[string]string{"error": "bad"})
		return
	}
	if f.parts[id] == nil {
		f.parts[id] = map[int][]byte{}
	}
	f.parts[id][n] = body
	f.puts++
	reply(200, map[string]string{"status": "uploading"})
}

func (f *fakeObjects) joined(id string) []byte {
	var out []byte
	for n := range len(f.parts[id]) {
		out = append(out, f.parts[id][n]...)
	}
	return out
}

func TestPushObjectsResumeAndRetry(t *testing.T) {
	data := make([]byte, 95)
	_, _ = rand.Read(data)
	path := filepath.Join(t.TempDir(), "a.zip")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeObjects{parts: map[string]map[int][]byte{}, fail: map[string]int{"/v1/dev/objects/" + sha(data) + "/parts/3": 1}, dieAfter: 4}
	srv := httptest.NewServer(f)
	defer srv.Close()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	c := client{base: srv.URL, keyID: "k", priv: priv}
	objs := []localObject{{Kind: "zip", SHA256: sha(data), Size: int64(len(data)), path: path}}
	if err := c.pushObjects("遊戲", objs); err == nil || !strings.Contains(err.Error(), "接著傳") {
		t.Fatalf("中斷要回報錯誤與怎麼繼續：%v", err)
	}
	if f.puts != 4 {
		t.Fatalf("中斷前傳了 %d 段", f.puts)
	}
	f.dieAfter = 0
	if err := c.pushObjects("遊戲", objs); err != nil {
		t.Fatal(err)
	}
	if f.puts != 10 || !bytes.Equal(f.joined(sha(data)), data) {
		t.Fatalf("續傳只補缺的部分：共 %d 段", f.puts)
	}
	if err := c.pushObjects("遊戲", objs); err != nil || f.puts != 10 {
		t.Fatalf("已經傳完的不重傳：%v %d", err, f.puts)
	}
}

func TestAssetManifestAndConfig(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"index.html": "x", "assets/b.bin": "bb", "assets/a.bin": "aa"})
	files, _ := scanWeb(dir, "assets", func(string) {})
	objs, err := hashAssets(files)
	if err != nil || len(objs) != 2 {
		t.Fatal(objs, err)
	}
	m, err := assetManifest(files, objs)
	want := `{"files":[{"path":"assets/a.bin","sha256":"` + sha([]byte("aa")) + `","size":2},{"path":"assets/b.bin","sha256":"` + sha([]byte("bb")) + `","size":2}]}`
	if err != nil || string(m.data) != want {
		t.Fatalf("清單：%s", m.data)
	}
	for _, c := range []struct {
		a    assetsConfig
		want string
	}{
		{assetsConfig{Enabled: true, Dir: "../x"}, levelSchema},
		{assetsConfig{Enabled: true, Dir: "none", LazyLoading: true}, levelBuild},
		{assetsConfig{Enabled: true, Dir: "assets", Hosting: "s3", LazyLoading: true}, levelSchema},
		{assetsConfig{Enabled: true, Dir: "assets"}, levelWarn},
		{assetsConfig{Enabled: true, Dir: "assets", LazyLoading: true}, ""},
		{assetsConfig{Dir: "../x"}, ""},
	} {
		got := ""
		checkAssets(&project{Assets: &c.a}, dir, func(level, format string, a ...any) {
			if got == "" { // 第一個問題
				got = level
			}
		})
		if got != c.want {
			t.Errorf("%+v：%q，預期 %q", c.a, got, c.want)
		}
	}
}
