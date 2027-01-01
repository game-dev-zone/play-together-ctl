package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/game-dev-zone/play-together-ctl/internal/playtogether"
)

// 本機假平台的點數下注：宣告、平台核准、三種流程（含機台型）、重送、上限、牌桌守恆、玩家與房間狀態。
func TestFakePoints(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	fp := newFakePlatform(pub)
	srv := httptest.NewServer(fp.handler(nil))
	t.Cleanup(srv.Close)
	c := &playtogether.Client{BaseURL: srv.URL, KeyID: fakeKeyID, PrivateKey: priv}
	ctx := context.Background()
	apiErr := func(err error) (int, string) {
		var e *playtogether.APIError
		if errors.As(err, &e) {
			return e.Status, e.Code
		}
		if err != nil {
			return 0, err.Error()
		}
		return 200, ""
	}
	expect := func(what string, err error, status int, code string) {
		t.Helper()
		if s, c := apiErr(err); s != status || c != code {
			t.Fatalf("%s：要 %d %s，結果 %d %s", what, status, code, s, c)
		}
	}
	join := func(code string) *fakePlayer {
		lc, p, _, err := fp.issue(code)
		must(t, err)
		_, err = c.ExchangeLaunchCode(ctx, lc)
		must(t, err)
		return p
	}
	p1, p2, p3 := join("p1"), join("p2"), join("p3")
	roomID := fp.currentRoom()
	bet := func(p *fakePlayer, id string, stake, payout int64) playtogether.Bet {
		return playtogether.Bet{RoomID: roomID, PlayerID: p.ID, BetID: id, RoundID: "round-1", Stake: stake, Payout: payout}
	}

	// 沒有宣告 economy.platformPointsStake：一律 403 declaration_required
	_, err := c.GetPointsBalance(ctx, roomID, p1.ID)
	expect("沒有宣告", err, 403, "declaration_required")
	_, err = c.SettleBet(ctx, bet(p1, "b0", 10, 0))
	expect("沒有宣告", err, 403, "declaration_required")
	fp.pointsStake = true

	b, err := c.GetPointsBalance(ctx, roomID, p1.ID)
	must(t, err)
	if b.Balance != fakePointsStart || !b.Enabled || b.StakeLeftToday != fakeDailyStakeCap || b.Epoch != 0 || b.MaxStake != 100 || b.MaxPayout != 1000 || b.MaxBuyIn != 300 || !b.TestPoints {
		t.Fatalf("餘額：%+v", b)
	}

	// 一次結算＋重送＋內容不同
	r, err := c.SettleBet(ctx, bet(p1, "b1", 10, 30))
	must(t, err)
	if r.Status != "settled" || r.BeforeBalance != 1000 || r.Balance != 1020 || r.Payout == nil || *r.Payout != 30 || r.Replayed || !r.TestPoints {
		t.Fatalf("一次結算：%+v", r)
	}
	r, err = c.SettleBet(ctx, bet(p1, "b1", 10, 30))
	must(t, err)
	if !r.Replayed || r.Balance != 1020 || r.BeforeBalance != 1000 {
		t.Fatalf("重送要回傳原結果：%+v", r)
	}
	_, err = c.SettleBet(ctx, bet(p1, "b1", 10, 40))
	expect("同一張注單不同內容", err, 409, "idempotency_conflict")
	_, err = c.SettleBet(ctx, bet(p1, "b-big", 101, 0))
	expect("單筆下注上限", err, 400, "bad_amount")
	_, err = c.SettleBet(ctx, bet(p1, "b-big", 1, 1001))
	expect("單筆派彩上限", err, 400, "bad_amount")
	old := bet(p1, "b-old", 1, 0)
	old.Epoch = 1
	_, err = c.SettleBet(ctx, old)
	expect("局數不對", err, 409, "epoch_mismatch")

	// 先扣後派
	r, err = c.StakeBet(ctx, bet(p1, "b2", 20, 0))
	must(t, err)
	if r.Status != "staked" || r.BeforeBalance != 1020 || r.Balance != 1000 || r.Payout != nil {
		t.Fatalf("先扣：%+v", r)
	}
	r, err = c.PayoffBet(ctx, "b2", 50, "win")
	must(t, err)
	if r.Status != "settled" || r.BeforeBalance != 1000 || r.Balance != 1050 {
		t.Fatalf("派彩：%+v", r)
	}
	r, err = c.PayoffBet(ctx, "b2", 50, "win")
	must(t, err)
	if !r.Replayed || r.Balance != 1050 {
		t.Fatalf("派彩重送：%+v", r)
	}
	r, err = c.StakeBet(ctx, bet(p1, "b2", 20, 0))
	must(t, err)
	if !r.Replayed || r.Status != "staked" || r.Balance != 1000 {
		t.Fatalf("派彩後重送下注，要回傳下注當時的回執：%+v", r)
	}
	_, err = c.PayoffBet(ctx, "b2", 60, "")
	expect("已經派彩", err, 409, "bet_settled")
	_, err = c.CancelBet(ctx, "b2")
	expect("已經派彩不能取消", err, 409, "bet_settled")
	_, err = c.PayoffBet(ctx, "b1", 0, "")
	expect("一次結算的注單不能派彩", err, 409, "bet_settled")

	_, err = c.StakeBet(ctx, bet(p1, "b3", 20, 0))
	must(t, err)
	r, err = c.CancelBet(ctx, "b3")
	must(t, err)
	if r.Status != "cancelled" || r.BeforeBalance != 1030 || r.Balance != 1050 {
		t.Fatalf("取消：%+v", r)
	}
	r, err = c.CancelBet(ctx, "b3")
	must(t, err)
	if !r.Replayed {
		t.Fatalf("取消重送：%+v", r)
	}
	_, err = c.PayoffBet(ctx, "b3", 0, "")
	expect("已經取消", err, 409, "bet_cancelled")
	_, err = c.CancelBet(ctx, "nope")
	expect("沒有這張注單", err, 404, "bet_not_found")

	// 牌桌（玩家之間）：守恆、每日上限（p1 今天 10+20=30，取消的不算）
	tr, err := c.TableBuyIn(ctx, playtogether.TableBuyIn{RoomID: roomID, PlayerID: p1.ID, TableID: "T1", SessionID: "s1", Amount: 200})
	must(t, err)
	if tr.Status != "seated" || tr.BuyIn != 200 || tr.BeforeBalance != 1050 || tr.Balance != 850 || tr.House {
		t.Fatalf("入座：%+v", tr)
	}
	_, err = c.TableBuyIn(ctx, playtogether.TableBuyIn{RoomID: roomID, PlayerID: p1.ID, TableID: "T1", SessionID: "s1", Amount: 100})
	expect("同一次入座不同內容", err, 409, "idempotency_conflict")
	_, err = c.TableBuyIn(ctx, playtogether.TableBuyIn{RoomID: roomID, PlayerID: p1.ID, TableID: "T9", SessionID: "s-limit", Amount: 71})
	expect("每日上限（30＋200＋71）", err, 409, "daily_limit")
	_, err = c.TableBuyIn(ctx, playtogether.TableBuyIn{RoomID: roomID, PlayerID: p1.ID, TableID: "T9", SessionID: "s-big", Amount: 301})
	expect("單次入座上限", err, 400, "bad_amount")
	_, err = c.TableBuyIn(ctx, playtogether.TableBuyIn{RoomID: roomID, PlayerID: p2.ID, TableID: "T1", SessionID: "s2", Amount: 100})
	must(t, err)
	_, err = c.TableBuyIn(ctx, playtogether.TableBuyIn{RoomID: roomID, PlayerID: p2.ID, TableID: "T1", SessionID: "s-mix", Amount: 10, House: true})
	expect("同一張桌混用機台型", err, 409, "table_mode_mismatch")
	tr, err = c.TableCashOut(ctx, "s1", 250)
	must(t, err)
	if tr.Status != "left" || tr.CashOut == nil || *tr.CashOut != 250 || tr.Balance != 1100 {
		t.Fatalf("轉出：%+v", tr)
	}
	_, err = c.TableCashOut(ctx, "s2", 51)
	expect("轉出超過桌上剩下的", err, 409, "table_overdraw")
	_, err = c.TableCashOut(ctx, "s2", 50)
	must(t, err)
	tr, err = c.TableCashOut(ctx, "s2", 50)
	must(t, err)
	if !tr.Replayed {
		t.Fatalf("轉出重送：%+v", tr)
	}
	_, err = c.TableCashOut(ctx, "s2", 0)
	expect("已經轉出", err, 409, "session_closed")
	_, err = c.TableCashOut(ctx, "nope", 0)
	expect("沒有這次入座", err, 404, "session_not_found")

	// 機台型：轉出可以多於轉入（一次最多淨贏 1,000），淨贏算進每日派彩上限（p2 今天 100）
	tr, err = c.TableBuyIn(ctx, playtogether.TableBuyIn{RoomID: roomID, PlayerID: p2.ID, TableID: "fish", SessionID: "h1", Amount: 100, House: true})
	must(t, err)
	if !tr.House || tr.Balance != 850 {
		t.Fatalf("機台轉入：%+v", tr)
	}
	_, err = c.TableCashOut(ctx, "h1", 1101)
	expect("機台淨贏超過 1,000", err, 400, "bad_amount")
	tr, err = c.TableCashOut(ctx, "h1", 1100)
	must(t, err)
	if !tr.House || tr.Balance != 1950 {
		t.Fatalf("機台轉出：%+v", tr)
	}
	for i := range 4 { // 派彩 1000 × 4 ＋ 機台淨贏 1000 ＝ 5000
		_, err = c.SettleBet(ctx, bet(p2, fmt.Sprintf("big-%d", i), 1, 1000))
		must(t, err)
	}
	_, err = c.SettleBet(ctx, bet(p2, "big-x", 1, 1))
	expect("每日派彩上限", err, 409, "game_payout_limit")
	_, err = c.SettleBet(ctx, bet(p2, "big-0", 1, 0))
	expect("上限擋下的不影響重送比對", err, 409, "idempotency_conflict")

	// 點數不夠、沒有開啟點數玩法
	fp.mu.Lock()
	fp.pointsLocked().balance["p3"] = 5
	fp.mu.Unlock()
	_, err = c.SettleBet(ctx, bet(p3, "p3-1", 10, 0))
	expect("點數不夠", err, 402, "insufficient_test_points")
	must(t, fp.pointsControl("points-grant", "p3", ""))
	_, err = c.SettleBet(ctx, bet(p3, "p3-1", 10, 0))
	must(t, err)
	must(t, fp.pointsControl("points-toggle", "p3", ""))
	_, err = c.StakeBet(ctx, bet(p3, "p3-2", 10, 0))
	expect("沒有開啟點數玩法", err, 409, "points_not_enabled")
	b, err = c.GetPointsBalance(ctx, roomID, p3.ID)
	must(t, err)
	if b.Enabled || b.StakeLeftToday != 0 || b.Balance != 495 {
		t.Fatalf("沒有開啟時的餘額：%+v", b)
	}

	// 平台核准：未核准、停權只擋新的操作；已經成立的注單與入座照樣結束，重送照樣回傳
	_, err = c.StakeBet(ctx, bet(p1, "b4", 10, 0))
	must(t, err)
	_, err = c.TableBuyIn(ctx, playtogether.TableBuyIn{RoomID: roomID, PlayerID: p1.ID, TableID: "T2", SessionID: "s5", Amount: 20})
	must(t, err)
	must(t, fp.pointsControl("points-approval", "", "pending"))
	_, err = c.GetPointsBalance(ctx, roomID, p1.ID)
	expect("未核准查餘額", err, 403, "points_not_approved")
	_, err = c.SettleBet(ctx, bet(p1, "b5", 10, 0))
	expect("未核准結算", err, 403, "points_not_approved")
	_, err = c.SettleBet(ctx, bet(p1, "b1", 10, 30))
	must(t, err)
	must(t, fp.pointsControl("points-approval", "", "suspended"))
	_, err = c.StakeBet(ctx, bet(p1, "b5", 10, 0))
	expect("停權先扣", err, 403, "points_suspended")
	_, err = c.TableBuyIn(ctx, playtogether.TableBuyIn{RoomID: roomID, PlayerID: p1.ID, TableID: "T2", SessionID: "s6", Amount: 20})
	expect("停權入座", err, 403, "points_suspended")
	_, err = c.PayoffBet(ctx, "b4", 0, "")
	must(t, err)
	_, err = c.TableCashOut(ctx, "s5", 20)
	must(t, err)
	if fp.pointsControl("points-approval", "", "maybe") == nil {
		t.Fatal("不認得的核准狀態要拒絕")
	}
	must(t, fp.pointsControl("points-approval", "", "approved"))

	// 被踢、關房：不能下注；已經成立的注單仍然可以派彩
	_, err = c.StakeBet(ctx, bet(p1, "b6", 10, 0))
	must(t, err)
	fp.kick("p2")
	_, err = c.GetPointsBalance(ctx, roomID, p2.ID)
	expect("被踢的人", err, 409, "player_not_in_room")
	fp.closeRoom()
	_, err = c.SettleBet(ctx, bet(p1, "b7", 1, 0))
	expect("房間關閉", err, 409, "room_closed")
	_, err = c.PayoffBet(ctx, "b6", 5, "")
	must(t, err)
	_, err = c.GetPointsBalance(ctx, "r_"+"AAAAAAAAAAAAAAAAAAAAAA", p1.ID)
	expect("沒有這個房間", err, 404, "room_not_found")

	// 控制面板的狀態
	st := fp.state(0).Points
	if !st.Declared || st.Approval != "approved" || len(st.Players) != 3 || len(st.Txs) == 0 || len(st.Open) != 0 {
		t.Fatalf("面板狀態：%+v", st)
	}
	if st.Players[0].Code != "p1" || st.Players[0].StakeToday != 30+200+10+20+10 {
		t.Fatalf("面板的玩家：%+v", st.Players[0])
	}
}

func TestDevPointsStake(t *testing.T) {
	for raw, want := range map[string]bool{"": false, `{"platformPointsStake": false}`: false, `{"realMoney": false}`: false, `{"platformPointsStake": true}`: true} {
		p := &project{}
		if raw != "" {
			p.Economy = []byte(raw)
		}
		if got := devPointsStake(p); got != want {
			t.Errorf("%s：%v", raw, got)
		}
	}
	if devPointsStake(nil) {
		t.Error("nil 專案")
	}
}

// 本機假平台的整桌接口：open、settle、void（含先作廢）、最後離座要結清、牌桌到期的規則、重新開始被擋、回應遺失。
func TestFakeTables(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	fp := newFakePlatform(pub)
	fp.pointsStake = true
	clock := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	fp.now = func() time.Time { return clock }
	srv := httptest.NewServer(fp.handler(nil))
	t.Cleanup(srv.Close)
	c := &playtogether.Client{BaseURL: srv.URL, KeyID: fakeKeyID, PrivateKey: priv, Now: func() time.Time { return clock }}
	ctx := context.Background()
	code := func(err error) string {
		var e *playtogether.APIError
		if errors.As(err, &e) {
			return e.Code
		}
		if err != nil {
			return err.Error()
		}
		return ""
	}
	want := func(what string, err error, c string) {
		t.Helper()
		if got := code(err); got != c {
			t.Fatalf("%s：要 %q，結果 %q", what, c, got)
		}
	}
	join := func(code string) *fakePlayer {
		lc, p, _, err := fp.issue(code)
		must(t, err)
		_, err = c.ExchangeLaunchCode(ctx, lc)
		must(t, err)
		return p
	}
	p1, p2, p3 := join("p1"), join("p2"), join("p3")
	roomID := fp.currentRoom()
	bal := func(code string) int64 { fp.mu.Lock(); defer fp.mu.Unlock(); return fp.pointsLocked().bal(code) }
	seats := func(table string, amount int64, ps ...*fakePlayer) []playtogether.TableSeat {
		var out []playtogether.TableSeat
		for _, p := range ps {
			out = append(out, playtogether.TableSeat{PlayerID: p.ID, SessionID: table + "-" + p.Code, Amount: amount})
		}
		return out
	}

	// open → 重送（順序不同）→ settle（加總不對、名單不對、正確）→ 重送
	st, err := c.TableOpen(ctx, playtogether.TableOpen{RoomID: roomID, TableID: "t1", Seats: seats("t1", 100, p1, p2)})
	must(t, err)
	if st.TableStatus != "open" || st.Remaining != 200 || bal("p1") != fakePointsStart-100 {
		t.Fatalf("open：%+v", st)
	}
	st, err = c.TableOpen(ctx, playtogether.TableOpen{RoomID: roomID, TableID: "t1", Seats: seats("t1", 100, p2, p1)})
	must(t, err)
	if !st.Replayed || bal("p1") != fakePointsStart-100 {
		t.Fatalf("重送：%+v", st)
	}
	_, err = c.TableOpen(ctx, playtogether.TableOpen{RoomID: roomID, TableID: "t1", Seats: seats("t1", 90, p1, p2)})
	want("同一個桌號 open 內容不同", err, "idempotency_conflict")
	if err := fp.restart(); err == nil || !strings.Contains(err.Error(), "points_table_open") {
		t.Fatalf("有進行中的牌桌不能重新開始：%v", err)
	}
	_, err = c.TableSettle(ctx, playtogether.TableSettle{RoomID: roomID, TableID: "t1", Payouts: []playtogether.TablePayout{{SessionID: "t1-p1", Amount: 150}, {SessionID: "t1-p2", Amount: 0}}})
	want("加總不對", err, "table_remaining_mismatch")
	var apiE *playtogether.APIError
	if !errors.As(err, &apiE) || apiE.Remaining == nil || *apiE.Remaining != 200 || apiE.Table == nil {
		t.Fatalf("要帶剩餘與現況：%+v", apiE)
	}
	_, err = c.TableSettle(ctx, playtogether.TableSettle{RoomID: roomID, TableID: "t1", Payouts: []playtogether.TablePayout{{SessionID: "t1-p1", Amount: 200}}})
	want("名單不對", err, "payouts_mismatch")
	settle := playtogether.TableSettle{RoomID: roomID, TableID: "t1", Payouts: []playtogether.TablePayout{{SessionID: "t1-p1", Amount: 170}, {SessionID: "t1-p2", Amount: 30}}}
	st, err = c.TableSettle(ctx, settle)
	must(t, err)
	if st.TableStatus != "settled" || bal("p1") != fakePointsStart+70 {
		t.Fatalf("settle：%+v", st)
	}
	st, err = c.TableSettle(ctx, settle)
	must(t, err)
	if !st.Replayed || bal("p1") != fakePointsStart+70 {
		t.Fatalf("settle 重送：%+v", st)
	}
	_, err = c.TableBuyIn(ctx, playtogether.TableBuyIn{RoomID: roomID, PlayerID: p3.ID, TableID: "t1", SessionID: "t1-late", Amount: 10})
	want("關閉的桌不能轉入", err, "table_closed")
	if err := fp.restart(); err != nil {
		t.Fatalf("結算後可以重新開始：%v", err)
	}
	epoch := int32(fp.room.Epoch)

	// 先作廢、後 open：沒有人被扣點
	_, err = c.TableVoid(ctx, roomID, "t2", "open 沒有回應")
	must(t, err)
	_, err = c.TableOpen(ctx, playtogether.TableOpen{RoomID: roomID, Epoch: epoch, TableID: "t2", Seats: seats("t2", 50, p1, p2)})
	want("作廢後 open", err, "table_closed")

	// open 其中一人點數不夠：所有人都不扣點，帶 playerId
	fp.mu.Lock()
	fp.pointsLocked().balance["p3"] = 5
	fp.mu.Unlock()
	before := bal("p1")
	_, err = c.TableOpen(ctx, playtogether.TableOpen{RoomID: roomID, Epoch: epoch, TableID: "t3", Seats: seats("t3", 50, p1, p3)})
	want("點數不夠", err, "insufficient_test_points")
	if !errors.As(err, &apiE) || apiE.PlayerID != p3.ID || bal("p1") != before {
		t.Fatalf("要指出是誰、其他人不扣點：%+v", apiE)
	}

	// 回應遺失：平台處理了，遊戲伺服器收到 504；重送拿到原結果
	must(t, fp.pointsControl("points-drop", "", ""))
	_, err = c.TableOpen(ctx, playtogether.TableOpen{RoomID: roomID, Epoch: epoch, TableID: "t4", Seats: seats("t4", 40, p1, p2)})
	want("回應遺失", err, "gateway_timeout")
	st, err = c.TableOpen(ctx, playtogether.TableOpen{RoomID: roomID, Epoch: epoch, TableID: "t4", Seats: seats("t4", 40, p1, p2)})
	must(t, err)
	if !st.Replayed || st.TableStatus != "open" {
		t.Fatalf("重送要拿到原結果：%+v", st)
	}
	if err := fp.restart(); err == nil || !strings.Contains(err.Error(), "points_table_open") {
		t.Fatalf("有進行中的牌桌不能重新開始：%v", err)
	}
	// 作廢：全部退回
	before = bal("p1")
	st, err = c.TableVoid(ctx, roomID, "t4", "測試")
	must(t, err)
	if st.TableStatus != "voided" || bal("p1") != before+40 || st.Seats[0].Status != "refunded" || st.Seats[0].Returned != 40 {
		t.Fatalf("作廢：%+v", st)
	}

	// 一筆一筆的轉入轉出：最後離座要結清；有人轉出後不能作廢
	buy := func(table string, p *fakePlayer, amount int64) {
		t.Helper()
		_, err := c.TableBuyIn(ctx, playtogether.TableBuyIn{RoomID: roomID, PlayerID: p.ID, Epoch: epoch, TableID: table, SessionID: table + "-" + p.Code, Amount: amount})
		must(t, err)
	}
	buy("t5", p1, 30)
	buy("t5", p2, 30)
	_, err = c.TableOpen(ctx, playtogether.TableOpen{RoomID: roomID, Epoch: epoch, TableID: "t5", Seats: seats("t5x", 10, p1, p3)})
	want("單人 buyin 開的桌不能 open", err, "table_exists")
	r, err := c.TableCashOut(ctx, "t5-p1", 50)
	must(t, err)
	if r.TableStatus != "open" || r.Remaining == nil || *r.Remaining != 10 {
		t.Fatalf("轉出的回應要帶牌桌現況：%+v", r)
	}
	_, err = c.TableVoid(ctx, roomID, "t5", "x")
	want("有人轉出後不能作廢", err, "table_has_cashouts")
	_, err = c.TableCashOut(ctx, "t5-p2", 0)
	want("最後離座要結清", err, "table_remaining_mismatch")
	if !errors.As(err, &apiE) || apiE.TableStatus != "open" {
		t.Fatalf("最後離座的錯誤要帶 tableStatus：%+v", apiE)
	}
	_, err = c.TableCashOut(ctx, "t5-p2", 10)
	must(t, err)

	// 牌桌到期：沒有輸贏 → 全部退回；只剩一人 → 他拿剩下的；其他 → 轉人工
	fp.mu.Lock()
	fp.pointsLocked().balance["p3"] = 1000
	fp.mu.Unlock()
	buy("e1", p1, 20)
	buy("e1", p2, 20)
	buy("e2", p1, 20)
	buy("e2", p2, 20)
	_, err = c.TableCashOut(ctx, "e2-p1", 35)
	must(t, err)
	buy("e3", p1, 20)
	buy("e3", p2, 20)
	buy("e3", p3, 20)
	_, err = c.TableCashOut(ctx, "e3-p1", 50)
	must(t, err)
	must(t, fp.pointsControl("points-expire", "", ""))
	if err := fp.restart(); err != nil {
		t.Fatalf("到期的桌不擋重新開始：%v", err)
	}
	epoch = int32(fp.room.Epoch)
	b1 := bal("p1")
	_, err = c.TableCashOut(ctx, "e1-p1", 20)
	want("到期後轉出", err, "session_expired")
	if !errors.As(err, &apiE) || apiE.Table == nil || apiE.Table.TableStatus != "timed_out" || bal("p1") != b1+20 {
		t.Fatalf("到期要全部退回並附結果：%+v %d", apiE, bal("p1"))
	}
	fp.mu.Lock()
	state := fp.pointsStateLocked() // 控制面板更新：相當於定期工作
	e2, e3 := fp.pointsLocked().tableLocked(roomID, "e2"), fp.pointsLocked().tableLocked(roomID, "e3")
	fp.mu.Unlock()
	if e2.Status != "timed_out" || e3.Status != "manual" || len(state.Tables) != 1 {
		t.Fatalf("到期規則：e2 %s、e3 %s、面板 %d 張", e2.Status, e3.Status, len(state.Tables))
	}
	_, err = c.TableCashOut(ctx, "e3-p2", 0)
	want("轉人工", err, "session_manual")
	_, err = c.TableSettle(ctx, playtogether.TableSettle{RoomID: roomID, TableID: "e3", Payouts: []playtogether.TablePayout{}})
	want("轉人工", err, "table_manual")

	// 過了 6 小時的時鐘：剩餘 0 的固定桌號不會到期、可以繼續用
	clock = clock.Add(7 * time.Hour)
	buy("fixed", p1, 10)
	buy("fixed", p2, 10)
	_, err = c.TableCashOut(ctx, "fixed-p1", 20)
	must(t, err)
	_, err = c.TableCashOut(ctx, "fixed-p2", 0)
	must(t, err)
	clock = clock.Add(7 * time.Hour)
	_, err = c.TableBuyIn(ctx, playtogether.TableBuyIn{RoomID: roomID, PlayerID: p1.ID, Epoch: epoch, TableID: "fixed", SessionID: "fixed-r2", Amount: 10})
	must(t, err)

	// 24 小時：桌上有入座超過 24 小時時停止新的轉入（其他人持續有活動，桌不會到期）
	for h := 0; h < 25; h += 5 {
		clock = clock.Add(5 * time.Hour)
		r, err := c.TableBuyIn(ctx, playtogether.TableBuyIn{RoomID: roomID, PlayerID: p2.ID, Epoch: epoch, TableID: "fixed", SessionID: fmt.Sprintf("fixed-k%d", h), Amount: 1})
		if h < 20 {
			must(t, err)
			_, err = c.TableCashOut(ctx, fmt.Sprintf("fixed-k%d", h), 1)
			must(t, err)
			continue
		}
		want("超過 24 小時停止轉入", err, "table_draining")
		_ = r
		// 和平台相同：桌況先於玩家檢查（局數錯也是 table_draining）
		_, err = c.TableBuyIn(ctx, playtogether.TableBuyIn{RoomID: roomID, PlayerID: p3.ID, Epoch: epoch + 9, TableID: "fixed", SessionID: "fixed-bad-epoch", Amount: 1})
		want("桌況先檢查", err, "table_draining")
	}
	r, err = c.TableCashOut(ctx, "fixed-r2", 10)
	must(t, err)
	if _, err := c.TableBuyIn(ctx, playtogether.TableBuyIn{RoomID: roomID, PlayerID: p2.ID, Epoch: epoch, TableID: "fixed", SessionID: "fixed-after", Amount: 1}); err != nil {
		t.Fatalf("那一筆離座後恢復：%v", err)
	}
}
