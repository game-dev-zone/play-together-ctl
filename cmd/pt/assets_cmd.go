package main

// pt limits：這款遊戲實際的容量上限與使用量。
// pt assets：大型素材（playtogether.json 的 assets）的上傳、查看、清除。

import (
	"errors"
	"flag"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

func cmdLimits(args []string) error {
	fs := flag.NewFlagSet("limits", flag.ExitOnError)
	_ = fs.Parse(reorder(args))
	_, c, err := projectClient()
	if err != nil {
		return err
	}
	l, err := fetchLimits(c)
	if err != nil {
		return err
	}
	if l == nil {
		fmt.Println("這個平台還沒有提供容量查詢；一般上限：")
		l = &platformLimits{Limits: generalLimits}
	} else {
		fmt.Printf("遊戲 %s：%s\n", l.GameID, map[bool]string{true: "已開通大型遊戲", false: "一般遊戲（要上傳大型遊戲請聯絡玩聚開通）"}[l.Limits.Large])
	}
	m := l.Limits
	fmt.Printf("  ZIP 壓縮檔　　%s\n  解壓後總容量　%s\n  單一檔案　　　%s\n  檔案數量　　　%d\n  目錄深度　　　%d 層\n",
		size(m.MaxZipBytes), size(m.MaxTotalBytes), size(m.MaxFileBytes), m.MaxFiles, m.MaxDepth)
	if m.StorageQuotaBytes > 0 {
		fmt.Printf("  團隊儲存空間　已使用 %s／%s（這款遊戲 %s）\n", size(l.Usage.TeamStorageBytes), size(m.StorageQuotaBytes), size(l.Usage.GameStorageBytes))
		traffic := "不限制"
		if m.GameTrafficBytes != nil {
			traffic = "上限 " + size(*m.GameTrafficBytes)
		} else if m.TeamTrafficBytes != nil {
			traffic = "團隊上限 " + size(*m.TeamTrafficBytes)
		}
		fmt.Printf("  本月流量　　　這款遊戲 %s、團隊 %s（%s）\n", size(l.Usage.GameTrafficBytes), size(l.Usage.TeamTrafficBytes), traffic)
	}
	return nil
}

type remoteAsset struct {
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
	Status   string `json:"status"`
	Problem  string `json:"problem"`
	Path     string `json:"path"`
	Versions int    `json:"versions"`
	Deleting bool   `json:"deleting"`
}

func fetchAssets(c client) ([]remoteAsset, error) {
	var out []remoteAsset
	after := ""
	for {
		var page struct {
			Assets []remoteAsset `json:"assets"`
			Next   string        `json:"next"`
		}
		q := url.Values{}
		if after != "" {
			q.Set("after", after)
		}
		if err := c.signedQuery("GET", "/v1/dev/assets", q, nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Assets...)
		if page.Next == "" || page.Next <= after {
			return out, nil
		}
		after = page.Next
	}
}

const assetsUsage = `用法：pt assets <子指令>
  upload              上傳素材資料夾裡平台還沒有的檔案（不建立版本；pt upload 也會自動做這一步）
  sync [-prune]       同 upload；-prune 另外刪除平台上「本機沒有、也沒有任何版本使用」的素材
  status              比對本機與平台：還要上傳多少
  list                平台上的素材（大小、狀態、有幾個版本使用）
  versions            各版本綁定的素材清單
  delete <SHA-256>… | -unused   刪除沒有任何版本使用的素材（-unused：全部沒有使用的）`

func cmdAssets(args []string) error {
	if len(args) == 0 {
		return errors.New(assetsUsage)
	}
	sub, args := args[0], args[1:]
	fs := flag.NewFlagSet("assets "+sub, flag.ExitOnError)
	prune := fs.Bool("prune", false, "sync：刪除本機沒有、也沒有任何版本使用的素材")
	unused := fs.Bool("unused", false, "delete：刪除所有沒有版本使用的素材")
	_ = fs.Parse(reorder(args))
	if !slices.Contains([]string{"upload", "sync", "status", "list", "versions", "delete"}, sub) {
		return errors.New(assetsUsage)
	}
	_, c, err := projectClient()
	if err != nil {
		return err
	}
	switch sub {
	case "upload", "sync", "status":
		return syncAssets(c, sub, *prune)
	case "list":
		list, err := fetchAssets(c)
		if err != nil {
			return err
		}
		var total int64
		for _, a := range list {
			total += a.Size
			note := fmt.Sprintf("%d 個版本使用", a.Versions)
			switch {
			case a.Deleting:
				note = "等待清除"
			case a.Status == "uploading":
				note = "還沒傳完"
			case a.Status == "uploaded":
				note = "等待核對"
			case a.Status == "failed":
				note = "失敗：" + a.Problem
			}
			fmt.Printf("%s  %10s  %s  %s\n", a.SHA256, size(a.Size), note, a.Path)
		}
		fmt.Printf("共 %d 個素材，%s\n", len(list), size(total))
	case "versions":
		var out struct {
			Versions []struct {
				Version        string    `json:"version"`
				Status         string    `json:"status"`
				ArtifactStatus string    `json:"artifactStatus"`
				ManifestSHA256 string    `json:"manifestSha256"`
				AssetCount     int       `json:"assetCount"`
				AssetBytes     int64     `json:"assetBytes"`
				ProgramBytes   int64     `json:"programBytes"`
				CreatedAt      time.Time `json:"createdAt"`
			} `json:"versions"`
		}
		if err := c.signed("GET", "/v1/dev/assets/versions", nil, &out); err != nil {
			return err
		}
		for _, v := range out.Versions {
			fmt.Printf("%-10s %s／%s　素材 %d 個（%s）　程式 %s　清單 %s　%s\n", v.Version, v.Status, v.ArtifactStatus, v.AssetCount, size(v.AssetBytes),
				size(v.ProgramBytes), v.ManifestSHA256[:min(12, len(v.ManifestSHA256))], v.CreatedAt.Local().Format("2006-01-02 15:04"))
		}
		if len(out.Versions) == 0 {
			fmt.Println("還沒有使用大型素材的版本")
		}
	case "delete":
		shas := fs.Args()
		if *unused == (len(shas) > 0) {
			return errors.New("用法：pt assets delete <SHA-256>… 或 pt assets delete -unused")
		}
		if *unused {
			list, err := fetchAssets(c)
			if err != nil {
				return err
			}
			for _, a := range list {
				if a.Versions == 0 && !a.Deleting {
					shas = append(shas, a.SHA256)
				}
			}
		}
		return deleteAssets(c, shas)
	}
	return nil
}

func deleteAssets(c client, shas []string) error {
	deleted := 0
	for batch := range slices.Chunk(shas, 1000) {
		var out struct {
			Deleted []string `json:"deleted"`
		}
		if err := c.signed("POST", "/v1/dev/assets/delete", map[string]any{"sha256": batch}, &out); err != nil {
			return err
		}
		deleted += len(out.Deleted)
	}
	fmt.Printf("已刪除 %d 個素材（平台約 10 分鐘內釋出空間）", deleted)
	if n := len(shas) - deleted; n > 0 {
		fmt.Printf("；%d 個還有版本使用或不存在，沒有刪除", n)
	}
	fmt.Println()
	return nil
}

func syncAssets(c client, sub string, prune bool) error {
	p, err := findProject()
	if err != nil {
		return err
	}
	if p.assetDir() == "" {
		return errors.New(`playtogether.json 沒有開啟大型素材：加上 "assets": {"enabled": true, "dir": "assets", "lazyLoading": true}`)
	}
	webDir := p.path(p.Web)
	var bad []string
	checkAssets(p, webDir, func(level, format string, a ...any) {
		if level == levelSchema || level == levelBuild {
			bad = append(bad, fmt.Sprintf(format, a...))
		}
	})
	if len(bad) > 0 {
		return errors.New(strings.Join(bad, "\n"))
	}
	// 和 pt upload 相同的硬性檢查（私鑰、密鑰檔、禁止的內容）：素材會公開在網路上，上傳前就要擋下
	if sub != "status" {
		for _, f := range checkProject(p, webDir) {
			if f.level == levelHard {
				return errors.New("沒有通過平台硬性規則，還沒有上傳：" + f.msg)
			}
		}
	}
	files, err := scanWeb(webDir, p.assetDir(), func(string) {})
	if err != nil {
		return err
	}
	lim, err := fetchLimits(c)
	if err != nil {
		return err
	}
	if lim == nil {
		return errors.New("這個平台還不支援大型素材")
	}
	files = slices.DeleteFunc(files, func(f webFile) bool { return !f.asset })
	if probs := checkSizes(files, lim); len(probs) > 0 {
		return errors.New("素材超出平台限制：\n  ・" + strings.Join(probs, "\n  ・"))
	}
	objs, err := hashAssets(files)
	if err != nil {
		return err
	}
	if sub != "status" {
		if err := c.pushObjects("素材", objs); err != nil {
			return err
		}
	}
	if sub == "upload" {
		fmt.Printf("素材已同步（%d 個檔案）\n", len(objs))
		return nil
	}
	remote, err := fetchAssets(c)
	if err != nil {
		return err
	}
	have, local := map[string]bool{}, map[string]bool{}
	for _, a := range remote {
		have[a.SHA256] = !a.Deleting && (a.Status == "ready" || a.Status == "uploaded")
	}
	var total, missing int64
	n := 0
	for _, o := range objs {
		if local[o.SHA256] {
			continue
		}
		local[o.SHA256] = true
		total += o.Size
		if !have[o.SHA256] {
			missing += o.Size
			n++
		}
	}
	var extra []string
	for _, a := range remote {
		if !local[a.SHA256] && a.Versions == 0 && !a.Deleting {
			extra = append(extra, a.SHA256)
		}
	}
	fmt.Printf("本機 %d 個檔案、%d 種內容（%s）；還要上傳 %d 個（%s）；平台上沒有版本使用、本機也沒有的 %d 個\n",
		len(objs), len(local), size(total), n, size(missing), len(extra))
	if sub == "sync" && prune && len(extra) > 0 {
		return deleteAssets(c, extra)
	}
	return nil
}
