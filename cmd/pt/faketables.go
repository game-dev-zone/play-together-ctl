package main

// pt dev 本機假平台：玩家之間的牌桌整桌處理（和玩聚平台的 table/open、table/settle、table/void、整桌到期相同的規則與錯誤代碼）。
//
//	牌桌狀態：open、settled（settle 結清）、voided（作廢，全部原額退回）、timed_out（到期依規則處理完）、manual（到期但規則處理不了，轉人工）
//	到期規則（桌上有人坐著，而且最後一次成功的轉入或轉出超過 6 小時）：
//	  桌上剩下的 = 還坐著的人的轉入總和（沒有輸贏）→ 全部原額退回
//	  剩下 0 → 還坐著的人轉出 0
//	  只剩一人坐著 → 他轉出剩下的
//	  其他 → 整桌轉人工（平台後台處理；遊戲伺服器的轉出回 session_manual、settle／void 回 table_manual）

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

func fakeTableKey(roomID, tableID string) string { return roomID + "/" + tableID }

// tableLocked：玩家之間的牌桌狀態（沒有就是 nil）。
func (p *fakePoints) tableLocked(roomID, tableID string) *fakeTable {
	return p.tables[fakeTableKey(roomID, tableID)]
}

// tableSeatsLocked：這張桌所有的入座（依建立順序；機台型不算）。
func (p *fakePoints) tableSeatsLocked(roomID, tableID string) []*fakeSeat {
	var out []*fakeSeat
	for _, s := range p.seats {
		if s.RoomID == roomID && s.TableID == tableID && !s.House {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b *fakeSeat) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// tableRemainingLocked：桌上剩下的（轉入總和 − 已轉出；退回的入座不算）與還坐著的入座。
func (p *fakePoints) tableRemainingLocked(roomID, tableID string) (int64, []*fakeSeat) {
	var r int64
	var seated []*fakeSeat
	for _, s := range p.tableSeatsLocked(roomID, tableID) {
		switch s.Status {
		case "seated":
			r += s.BuyIn
			seated = append(seated, s)
		case "left":
			r += s.BuyIn - *s.CashOut
		}
	}
	return r, seated
}

// tableView：回應與錯誤附上的牌桌現況。
func (f *fakePlatform) tableViewLocked(t *fakeTable) map[string]any {
	p := f.pointsLocked()
	r, _ := p.tableRemainingLocked(t.RoomID, t.TableID)
	seats := []map[string]any{}
	for _, s := range p.tableSeatsLocked(t.RoomID, t.TableID) {
		returned := int64(0)
		switch s.Status {
		case "left":
			returned = *s.CashOut
		case "refunded":
			returned = s.BuyIn
		}
		seats = append(seats, map[string]any{"playerId": f.players[s.Player].ID, "sessionId": s.ID, "buyin": s.BuyIn, "status": s.Status, "returned": returned})
	}
	status := t.Status
	if f.tableDrainingLocked(t) {
		status = "draining"
	}
	return map[string]any{"tableId": t.TableID, "tableStatus": status, "remaining": r, "seats": seats}
}

// tableDrainingLocked：open 的桌上有入座坐超過 24 小時（停止新的轉入；不存，推算）。
func (f *fakePlatform) tableDrainingLocked(t *fakeTable) bool {
	if t.Status != "open" {
		return false
	}
	_, seated := f.pointsLocked().tableRemainingLocked(t.RoomID, t.TableID)
	for _, s := range seated {
		if f.now().Sub(s.CreatedAt) > fakeTableDrain {
			return true
		}
	}
	return false
}

// withTableStatusLocked：玩家之間的牌桌的轉入、轉出回應加上目前的牌桌現況（tableStatus、remaining）。
func (f *fakePlatform) withTableStatusLocked(s *fakeSeat, out map[string]any) map[string]any {
	if s.House {
		return out
	}
	if t := f.pointsLocked().tableLocked(s.RoomID, s.TableID); t != nil {
		view := f.tableViewLocked(t)
		out["tableStatus"], out["remaining"] = view["tableStatus"], view["remaining"]
	}
	return out
}

// closedTableErr：牌桌已經關閉或轉人工時的錯誤（附現況）。
func (f *fakePlatform) closedTableErr(t *fakeTable) *fakePointsErr {
	var e *fakePointsErr
	switch t.Status {
	case "timed_out":
		e = pointsErr(409, "table_expired", "牌桌超過 6 小時沒有活動，平台已經依規則處理，看回應的 seats")
	case "manual":
		e = pointsErr(409, "table_manual", "牌桌到期但規則處理不了，已轉給平台人工處理")
	default:
		e = pointsErr(409, "table_closed", "牌桌已經是 "+t.Status+"，這個 tableId 不能再用")
	}
	return e.with(f.tableViewLocked(t))
}

// tableDueLocked：牌桌到期（open、有人坐著、最後一次成功的轉入或轉出超過 6 小時）。
func (f *fakePlatform) tableDueLocked(t *fakeTable) bool {
	if t.Status != "open" || f.now().Sub(t.LastActivity) <= fakeTableIdle {
		return false
	}
	_, seated := f.pointsLocked().tableRemainingLocked(t.RoomID, t.TableID)
	return len(seated) > 0
}

// resolveTableLocked：到期的牌桌依規則整桌處理。
func (f *fakePlatform) resolveTableLocked(t *fakeTable) {
	p := f.pointsLocked()
	r, seated := p.tableRemainingLocked(t.RoomID, t.TableID)
	var sum int64
	for _, s := range seated {
		sum += s.BuyIn
	}
	switch {
	case r == sum:
		for _, s := range seated {
			f.refundSeatLocked(s, "牌桌逾時退回")
		}
	case r == 0 || len(seated) == 1:
		for _, s := range seated {
			amount := int64(0)
			if r > 0 {
				amount = r
			}
			f.closeSeatLocked(s, amount, fakeHash(map[string]any{"op": "timeout", "amount": amount}), "牌桌逾時轉出")
		}
	default:
		t.Status = "manual"
		return
	}
	t.Status = "timed_out"
}

// resolveDueTablesLocked：相當於平台每分鐘的定期工作（控制面板更新時執行）。
func (f *fakePlatform) resolveDueTablesLocked() {
	for _, t := range f.pointsLocked().tables {
		if f.tableDueLocked(t) {
			f.resolveTableLocked(t)
		}
	}
}

func (f *fakePlatform) refundSeatLocked(s *fakeSeat, kind string) {
	s.CloseBefore = f.pointsLocked().bal(s.Player)
	f.addPointTxLocked(s.Player, kind, s.ID, s.BuyIn)
	s.Status, s.ClosedAt, s.CloseAfter = "refunded", f.now(), f.pointsLocked().bal(s.Player)
}

func (f *fakePlatform) closeSeatLocked(s *fakeSeat, amount int64, hash, kind string) {
	p := f.pointsLocked()
	s.CloseBefore = p.bal(s.Player)
	if amount > 0 {
		f.addPointTxLocked(s.Player, kind, s.ID, amount)
	}
	s.Status, s.CashOut, s.CashOutHash, s.ClosedAt, s.CloseAfter = "left", &amount, hash, f.now(), p.bal(s.Player)
}

// roomHasOpenTableLocked：房間有進行中的玩家之間牌桌（有人坐著、沒到期）：房主不能重新開始（points_table_open）。
func (f *fakePlatform) roomHasOpenTableLocked(roomID string) bool {
	if f.points == nil {
		return false
	}
	for _, t := range f.points.tables {
		if t.RoomID == roomID && t.Status == "open" && !f.tableDueLocked(t) {
			if _, seated := f.points.tableRemainingLocked(t.RoomID, t.TableID); len(seated) > 0 {
				return true
			}
		}
	}
	return false
}

// expireTablesNow：控制面板「牌桌到期」：把還有人坐著的牌桌當成 6 小時沒有活動（下一個請求或控制面板更新時處理）。
func (f *fakePlatform) expireTablesNowLocked() int {
	n := 0
	for _, t := range f.pointsLocked().tables {
		if t.Status != "open" {
			continue
		}
		if _, seated := f.points.tableRemainingLocked(t.RoomID, t.TableID); len(seated) > 0 {
			t.LastActivity = f.now().Add(-fakeTableIdle - 1)
			n++
		}
	}
	return n
}

// ---------- API ----------

// POST /v1/game/points/table/open {roomId, epoch, tableId, seats: [{playerId, sessionId, amount}]}
func (f *fakePlatform) pointsTableOpen(_ *http.Request, body []byte) (map[string]any, string, error) {
	var in struct {
		RoomID  string `json:"roomId"`
		Epoch   int32  `json:"epoch"`
		TableID string `json:"tableId"`
		Seats   []struct {
			PlayerID  string `json:"playerId"`
			SessionID string `json:"sessionId"`
			Amount    int64  `json:"amount"`
		} `json:"seats"`
	}
	if !strictPointsDecode(body, &in) || !fakeGameRefPattern.MatchString(in.TableID) || len(in.Seats) < 2 || len(in.Seats) > fakeMaxTableSeats {
		return nil, "", pointsErr(400, "bad_request", fmt.Sprintf("格式不符：roomId、epoch、tableId、seats（2～%d 人）", fakeMaxTableSeats))
	}
	players, sessions := map[string]bool{}, map[string]bool{}
	for _, s := range in.Seats {
		if !fakePlayerIDPattern.MatchString(s.PlayerID) || !fakeGameRefPattern.MatchString(s.SessionID) || players[s.PlayerID] || sessions[s.SessionID] {
			return nil, "", pointsErr(400, "bad_request", "每個座位的 playerId、sessionId 要有，而且不能重複")
		}
		if s.Amount <= 0 || s.Amount > fakeMaxBuyIn {
			return nil, "", pointsErr(400, "bad_amount", fmt.Sprintf("入座要 1～%d", fakeMaxBuyIn))
		}
		players[s.PlayerID], sessions[s.SessionID] = true, true
	}
	room, err := f.roomForPointsLocked(in.RoomID)
	if err != nil {
		return nil, "", err
	}
	sorted := slices.Clone(in.Seats)
	slices.SortFunc(sorted, func(a, b struct {
		PlayerID  string `json:"playerId"`
		SessionID string `json:"sessionId"`
		Amount    int64  `json:"amount"`
	}) int {
		return strings.Compare(a.SessionID, b.SessionID)
	})
	raw, _ := json.Marshal(sorted)
	h := fakeHash(map[string]any{"op": "open", "roomId": in.RoomID, "epoch": in.Epoch, "tableId": in.TableID, "seats": string(raw)})
	p := f.pointsLocked()
	if t := p.tableLocked(in.RoomID, in.TableID); t != nil {
		if t.OpenHash == h { // 重送：回傳目前的現況（之後作廢或結算了也看得出來）
			out := f.tableViewLocked(t)
			out["replayed"] = true
			return out, "整桌轉入 " + in.TableID + replayNote(true), nil
		}
		if t.Status != "open" {
			return nil, "", f.closedTableErr(t)
		}
		if t.OpenHash != "" {
			return nil, "", pointsErr(409, "idempotency_conflict", "這個 tableId 已經 open 過，這次的內容不同")
		}
		return nil, "", pointsErr(409, "table_exists", "這個 tableId 已經有人用 table/buyin 入座：table/open 只能用在新的桌號")
	}
	for _, s := range in.Seats {
		if p.seats[s.SessionID] != nil {
			return nil, "", pointsErr(409, "idempotency_conflict", "sessionId "+s.SessionID+" 已經用過").with(map[string]any{"sessionId": s.SessionID})
		}
	}
	if err := f.pointsGateLocked(); err != nil {
		return nil, "", err
	}
	codes := make([]string, len(in.Seats))
	for i, s := range in.Seats { // 先檢查所有人，任何一人不符合就都不扣點
		code, err := f.betGuardLocked(room, s.PlayerID, in.Epoch)
		if err == nil {
			err = f.stakeAllowedLocked(code, s.Amount)
		}
		if err == nil && p.bal(code) < s.Amount {
			err = pointsErr(402, "insufficient_test_points", fmt.Sprintf("剩 %d 點（控制面板可以發點數）", p.bal(code)))
		}
		if err != nil {
			return nil, "", err.(*fakePointsErr).with(map[string]any{"playerId": s.PlayerID})
		}
		codes[i] = code
	}
	t := &fakeTable{RoomID: in.RoomID, TableID: in.TableID, Status: "open", OpenHash: h, LastActivity: f.now()}
	p.tables[fakeTableKey(in.RoomID, in.TableID)] = t
	for i, s := range in.Seats {
		before := p.bal(codes[i])
		f.addPointTxLocked(codes[i], "牌桌轉入", s.SessionID, -s.Amount)
		p.seats[s.SessionID] = &fakeSeat{ID: s.SessionID, TableID: in.TableID, RoomID: in.RoomID, Player: codes[i], Status: "seated", BuyIn: s.Amount,
			Hash: fakeHash(map[string]any{"op": "open-seat", "table": in.TableID, "amount": s.Amount}), CreatedAt: f.now(), BuyInBefore: before, BuyInAfter: p.bal(codes[i])}
	}
	out := f.tableViewLocked(t)
	out["replayed"] = false
	return out, fmt.Sprintf("整桌轉入 %s（%d 人）", in.TableID, len(in.Seats)), nil
}

// POST /v1/game/points/table/settle {roomId, tableId, payouts: [{sessionId, amount}], result?}
func (f *fakePlatform) pointsTableSettle(_ *http.Request, body []byte) (map[string]any, string, error) {
	var in struct {
		RoomID  string `json:"roomId"`
		TableID string `json:"tableId"`
		Payouts []struct {
			SessionID string `json:"sessionId"`
			Amount    int64  `json:"amount"`
		} `json:"payouts"`
		Result string `json:"result"`
	}
	if !strictPointsDecode(body, &in) || !fakeGameRefPattern.MatchString(in.TableID) || len([]rune(in.Result)) > fakeResultMaxLen || len(in.Payouts) > fakeMaxTableSeats {
		return nil, "", pointsErr(400, "bad_request", "格式不符：roomId、tableId、payouts、result（選填，最多 500 字）")
	}
	pay := map[string]int64{}
	for _, x := range in.Payouts {
		if _, dup := pay[x.SessionID]; dup || !fakeGameRefPattern.MatchString(x.SessionID) || x.Amount < 0 {
			return nil, "", pointsErr(400, "bad_request", "payouts 的 sessionId 不能重複，amount 不能是負數")
		}
		pay[x.SessionID] = x.Amount
	}
	if _, err := f.roomForPointsLocked(in.RoomID); err != nil {
		return nil, "", err
	}
	keys := make([]string, 0, len(pay))
	for k := range pay {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s=%d", k, pay[k])
	}
	h := fakeHash(map[string]any{"op": "settle", "roomId": in.RoomID, "tableId": in.TableID, "payouts": strings.Join(parts, ","), "result": in.Result})
	p := f.pointsLocked()
	t := p.tableLocked(in.RoomID, in.TableID)
	if t == nil {
		for _, s := range p.seats {
			if s.RoomID == in.RoomID && s.TableID == in.TableID && s.House {
				return nil, "", pointsErr(409, "table_mode_mismatch", "機台型的桌不能用 table/settle")
			}
		}
		return nil, "", pointsErr(404, "table_not_found", "")
	}
	if t.SettleHash != "" && t.SettleHash == h {
		out := f.tableViewLocked(t)
		out["replayed"] = true
		return out, "整桌結算 " + in.TableID + replayNote(true), nil
	}
	if t.Status == "open" && f.tableDueLocked(t) {
		f.resolveTableLocked(t)
	}
	if t.Status != "open" {
		return nil, "", f.closedTableErr(t)
	}
	r, seated := p.tableRemainingLocked(in.RoomID, in.TableID)
	if len(seated) != len(pay) || slices.ContainsFunc(seated, func(s *fakeSeat) bool { _, ok := pay[s.ID]; return !ok }) {
		return nil, "", pointsErr(409, "payouts_mismatch", "payouts 要剛好列出所有還坐著的入座").with(f.tableViewLocked(t))
	}
	var sum int64
	for _, a := range pay {
		sum += a
	}
	if sum != r {
		return nil, "", pointsErr(409, "table_remaining_mismatch", fmt.Sprintf("payouts 加總 %d，桌上剩 %d", sum, r)).with(f.tableViewLocked(t))
	}
	for _, s := range seated {
		f.closeSeatLocked(s, pay[s.ID], fakeHash(map[string]any{"op": "settle", "amount": pay[s.ID]}), "牌桌結算")
	}
	t.Status, t.SettleHash = "settled", h
	out := f.tableViewLocked(t)
	out["replayed"] = false
	return out, fmt.Sprintf("整桌結算 %s（%d 人，共 %d）", in.TableID, len(seated), r), nil
}

// POST /v1/game/points/table/void {roomId, tableId, reason}
func (f *fakePlatform) pointsTableVoid(_ *http.Request, body []byte) (map[string]any, string, error) {
	var in struct {
		RoomID  string `json:"roomId"`
		TableID string `json:"tableId"`
		Reason  string `json:"reason"`
	}
	if !strictPointsDecode(body, &in) || !fakeGameRefPattern.MatchString(in.TableID) {
		return nil, "", pointsErr(400, "bad_request", "格式不符：roomId、tableId、reason")
	}
	if n := len([]rune(strings.TrimSpace(in.Reason))); n == 0 || n > fakeReasonMaxLen {
		return nil, "", pointsErr(400, "bad_reason", fmt.Sprintf("reason 要 1～%d 字", fakeReasonMaxLen))
	}
	if _, err := f.roomForPointsLocked(in.RoomID); err != nil {
		return nil, "", err
	}
	h := fakeHash(map[string]any{"op": "void", "roomId": in.RoomID, "tableId": in.TableID, "reason": in.Reason})
	p := f.pointsLocked()
	t := p.tableLocked(in.RoomID, in.TableID)
	if t == nil {
		for _, s := range p.seats {
			if s.RoomID == in.RoomID && s.TableID == in.TableID && s.House {
				return nil, "", pointsErr(409, "table_mode_mismatch", "機台型的桌不能用 table/void")
			}
		}
		// open 之前就作廢：記下桌號，之後的 open、buyin 一律 table_closed
		t = &fakeTable{RoomID: in.RoomID, TableID: in.TableID, Status: "voided", VoidHash: h, LastActivity: f.now()}
		p.tables[fakeTableKey(in.RoomID, in.TableID)] = t
		out := f.tableViewLocked(t)
		out["replayed"] = false
		return out, "作廢牌桌 " + in.TableID + "（還沒有人入座）", nil
	}
	if t.VoidHash == h {
		out := f.tableViewLocked(t)
		out["replayed"] = true
		return out, "作廢牌桌 " + in.TableID + replayNote(true), nil
	}
	if t.Status == "open" && f.tableDueLocked(t) {
		f.resolveTableLocked(t)
	}
	if t.Status != "open" {
		return nil, "", f.closedTableErr(t)
	}
	for _, s := range p.tableSeatsLocked(in.RoomID, in.TableID) {
		if s.Status == "left" {
			return nil, "", pointsErr(409, "table_has_cashouts", "已經有人轉出：用 table/settle 結算剩下的人").with(f.tableViewLocked(t))
		}
	}
	for _, s := range p.tableSeatsLocked(in.RoomID, in.TableID) {
		if s.Status == "seated" {
			f.refundSeatLocked(s, "牌桌作廢退回")
		}
	}
	t.Status, t.VoidHash = "voided", h
	out := f.tableViewLocked(t)
	out["replayed"] = false
	return out, "作廢牌桌 " + in.TableID + "：全部原額退回", nil
}
