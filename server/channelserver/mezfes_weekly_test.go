package channelserver

import (
	"bytes"
	"context"
	"encoding/binary"
	"strings"
	"testing"
	"time"

	"erupe-ce/common/gametime"
	"erupe-ce/common/stringsupport"
	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"
)

func TestMezWeeklyNoonAndNotices(t *testing.T) {
	monday := time.Date(2026, 11, 23, 3, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ now, want time.Time }{
		{monday.Add(-time.Nanosecond), monday.Add(-mezWeek)},
		{monday, monday}, {monday.Add(mezWeek - time.Nanosecond), monday},
	} {
		if got := mezWeekStart(tc.now); !got.Equal(tc.want) {
			t.Fatalf("start at %v: %v", tc.now, got)
		}
	}
	lines, total := mezAwardNotice([]mezAward{{467, 2, 7000}, {464, 4, 3000}, {465, 1, 50000}})
	if total != 60000 || len(lines) != 4 ||
		lines[0] != "메제포르타 페스타 참여로 길드 공헌 포인트를 60000 받았습니다." ||
		!strings.HasPrefix(lines[1], " ▷ 다같이 볼뻐끔") || !strings.HasSuffix(lines[1], "1위: 50000") ||
		!strings.HasPrefix(lines[2], " ▶ 울키 새총") || !strings.HasSuffix(lines[2], "참가상: 3000") ||
		!strings.HasPrefix(lines[3], " ▷ 냥련도") || !strings.HasSuffix(lines[3], "2위: 7000") {
		t.Fatalf("award %v: %q", total, lines)
	}
	if lines, _ := mezAwardNotice(nil); len(lines) != 0 {
		t.Fatal(lines)
	}
}

func TestMezDailyWindowReply(t *testing.T) {
	jst := time.FixedZone("JST", 9*60*60)
	g := cfg.GameplayOptions{MezFesDuration: 172800, MezFesDailyReset: true, MezFesResetHour: 12,
		MezFesSoloTickets: 5, MezFesGroupTickets: 1}
	for _, tc := range []struct {
		name         string
		now, eventAt time.Time
		wait         uint32
	}{
		{"before noon keeps yesterday", time.Date(2026, 12, 9, 11, 59, 30, 0, jst), time.Date(2026, 12, 8, 12, 0, 0, 0, jst), 30},
		{"noon starts today", time.Date(2026, 12, 9, 12, 0, 0, 0, jst), time.Date(2026, 12, 9, 12, 0, 0, 0, jst), 86400},
		{"last second still waits one", time.Date(2026, 12, 10, 11, 59, 59, 999_000_000, jst), time.Date(2026, 12, 9, 12, 0, 0, 0, jst), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := mezDailyWindowReply(g, tc.now)
			u := func(i int) uint32 { return binary.BigEndian.Uint32(b[i:]) }
			id := uint32(tc.eventAt.Unix())
			if len(b) != 28 || string(b[:4]) != "MZW1" || u(4) != tc.wait || u(8) != id || u(12) != id ||
				u(16) != id+7*86400 || u(20) != 5 || u(24) != 1 {
				t.Fatalf("reply %x", b)
			}
			// The live refresh must agree with what a fresh login would send.
			if w := gametimeWindow(g, tc.now); w.ID != id {
				t.Fatalf("login window %d, reply %d", w.ID, id)
			}
		})
	}

	server := createMockServer()
	server.erupeConfig.GameplayOptions = g
	s := createMockSession(1, server)
	handleMezWeekly(s, &mhfpacket.MsgMhfEnumerateItem{AckHandle: 9, CampaignID: mezWeeklyRequest | uint32(mezDailyWindowOp)})
	if data := assertMercenaryAck(t, s, 0).AckData; len(data) != 28 || string(data[:4]) != "MZW1" {
		t.Fatalf("window op %x", data)
	}
	// The window is read-only and never confirms or credits a weekly award.
	if s.mezUnseenGP != 0 || len(s.mezNotice) != 0 {
		t.Fatal("window request touched the weekly receipt")
	}
}

func gametimeWindow(g cfg.GameplayOptions, now time.Time) gametime.MezFesWindow {
	return gametime.MezFesWindowAt(now, g.MezFesDuration, g.MezFesDailyReset, g.MezFesResetHour)
}

func TestMezWeeklyBoothAndWalletPackets(t *testing.T) {
	db := SetupTestDB(t)
	server := createMockServer()
	server.db = db
	server.erupeConfig.RealClientMode = cfg.ZZ
	server.charRepo = NewCharacterRepository(db)
	server.mercenaryRepo = NewMercenaryRepository(db)
	uid := CreateTestUser(t, db, "mez_protocol")
	liveID := CreateTestCharacter(t, db, uid, "Live")
	offlineID := CreateTestCharacter(t, db, uid, "Offline")
	live := createMockSession(liveID, server)
	live.userID = uid
	exchange := func(s *Session, campaignID uint32) []byte {
		t.Helper()
		handleMsgMhfEnumerateItem(s, &mhfpacket.MsgMhfEnumerateItem{AckHandle: 7, CampaignID: campaignID})
		data := assertMercenaryAck(t, s, 0).AckData
		if len(data) < 12 || string(data[:4]) != "MZW1" {
			t.Fatalf("bad weekly response %x", data)
		}
		return data
	}
	query := func(s *Session, op uint32) []byte {
		return exchange(s, mezWeeklyRequest|op)
	}
	wallet := func(s *Session, room uint32) uint32 {
		return binary.BigEndian.Uint32(exchange(s, mezWeeklyWideWalletRequest|room)[8:])
	}
	week := mezWeekStart(time.Now())
	for i, id := range []uint32{liveID, offlineID} {
		if _, err := db.Exec(`INSERT INTO mezfes_plays(character_id,event_id,ticket_kind,stage_id,points,raw_score,scored_at)
			VALUES ($1,1,0,464,1,17,$2)`, id, week.Add(-time.Minute).Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	for _, stage := range []int{463, 465, 466, 467, 468, 469} {
		if _, err := db.Exec(`INSERT INTO mezfes_plays(character_id,event_id,ticket_kind,stage_id,points,raw_score,scored_at)
			VALUES ($1,1,0,$2,1,17,$3)`, liveID, stage, week.Add(-time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if board := query(live, 465); len(board) != 16 || binary.BigEndian.Uint32(board[8:]) != 0 || binary.BigEndian.Uint32(board[12:]) != 10000 {
		t.Fatalf("empty board %x", board)
	}
	for i, id := range []uint32{liveID, offlineID} {
		if _, err := db.Exec(`INSERT INTO mezfes_plays(character_id,event_id,ticket_kind,stage_id,points,raw_score,scored_at)
			VALUES ($1,1,0,464,1,$2,$3)`, id, i+1, week); err != nil {
			t.Fatal(err)
		}
	}
	board := query(live, 464)
	if len(board) != 104 || binary.BigEndian.Uint32(board[8:]) != 2 || binary.BigEndian.Uint32(board[12:]) != 1 ||
		binary.BigEndian.Uint32(board[16:]) != 2 || binary.BigEndian.Uint32(board[20:]) != 10000 ||
		!bytes.HasPrefix(board[24:], []byte("Offline\x00")) || binary.BigEndian.Uint32(board[100:]) != 3000 {
		t.Fatalf("ranked board %x", board)
	}
	for _, tc := range []struct {
		stage   uint32
		names   [3]string
		scores  [3]uint32
		rewards [4]uint32
	}{
		{465, [3]string{}, [3]uint32{}, [4]uint32{50000, 30000, 20000, 10000}},
		{464, [3]string{"Offline", "Live", ""}, [3]uint32{2, 1, 0}, [4]uint32{10000, 7000, 5000, 3000}},
	} {
		board := query(live, uint32(mezWeeklyAllRanks)|tc.stage)
		if len(board) != 148 || binary.BigEndian.Uint32(board[8:]) != 3 ||
			binary.BigEndian.Uint32(board[144:]) != tc.rewards[3] {
			t.Fatalf("full board for stage %d: %x", tc.stage, board)
		}
		for i, name := range tc.names {
			row := board[12+44*i : 12+44*(i+1)]
			if binary.BigEndian.Uint32(row) != uint32(i+1) ||
				binary.BigEndian.Uint32(row[4:]) != tc.scores[i] ||
				binary.BigEndian.Uint32(row[8:]) != tc.rewards[i] ||
				!bytes.Equal(bytes.TrimRight(row[12:], "\x00"), []byte(name)) {
				t.Fatalf("stage %d rank %d: %x", tc.stage, i+1, row)
			}
		}
	}
	// This session already loaded its wallet before the weekly cutoff.
	live.mezWalletLoaded = true
	live.mezChatReady = true
	if delta := binary.BigEndian.Uint32(query(live, 0x8000|mezLegacyWalletLimit)[8:]); delta != 0 {
		t.Fatalf("legacy client received an oversized delta: %d", delta)
	}
	if delta := binary.BigEndian.Uint32(exchange(live, mezWeeklyWalletRequest|mezWalletV3Limit)[8:]); delta != 0 {
		t.Fatalf("16-bit client received an oversized delta: %d", delta)
	}
	for _, room := range []uint32{1, 464, 65536, 131072, mezMaxWeeklyGP - 1} {
		if delta := wallet(live, room); delta != 0 {
			t.Fatalf("wallet room %d received an award of %d", room, delta)
		}
	}
	for i := 0; i < 2; i++ {
		if delta := wallet(live, mezMaxWeeklyGP); delta != 150000 {
			t.Fatalf("unacknowledged delta %d", delta)
		}
	}
	save := func(gp uint32) {
		handleMsgMhfSaveMercenary(live, &mhfpacket.MsgMhfSaveMercenary{GCP: gp})
		assertMercenaryAck(t, live, 0)
	}
	save(13)
	balance, err := readCharacterInt(live, "gcp")
	if err != nil || balance != 150013 {
		t.Fatalf("stale save lost reward: %d %v", balance, err)
	}
	query(live, 1)
	if !bytes.Contains((<-live.sendPackets).data, stringsupport.UTF8ToSJIS("울키 새총")) {
		t.Fatal("missing live chat")
	}
	save(150011)
	if wallet(live, mezMaxWeeklyGP) != 0 {
		t.Fatal("repeated credit")
	}
	balance, err = readCharacterInt(live, "gcp")
	if err != nil || balance != 150011 {
		t.Fatalf("post-ack save added the reward again: %d %v", balance, err)
	}
	offline := createMockSession(offlineID, server)
	offline.userID = uid
	login := func() {
		handleMsgMhfReadMercenaryW(offline, &mhfpacket.MsgMhfReadMercenaryW{})
		data := assertMercenaryAck(t, offline, 0).AckData
		if len(data) < 32 || !bytes.HasSuffix(data, []byte("MZD1MZW4MZW3MZW2MZW1RAP1RGE1")) || binary.BigEndian.Uint32(data[len(data)-32:]) != 7000 {
			t.Fatalf("login wallet %x", data)
		}
	}
	login()
	offline.mezChatReady = true
	offline.sendMezLoginNotice()
	if !bytes.Contains((<-offline.sendPackets).data, stringsupport.UTF8ToSJIS("울키 새총")) {
		t.Fatal("missing login chat")
	}
	login()
	if len(offline.sendPackets) != 0 {
		t.Fatal("duplicate login chat")
	}

	// Characters who did not participate receive no settlement chat.
	for _, online := range []bool{true, false} {
		name := "DidNotPlay"
		if online {
			name = "OnlineNoPlay"
		}
		id := CreateTestCharacter(t, db, uid, name)
		idle := createMockSession(id, server)
		idle.userID = uid
		if online {
			idle.mezWalletLoaded, idle.mezChatReady = true, true
			if delta := wallet(idle, mezMaxWeeklyGP); delta != 0 {
				t.Fatalf("nonparticipant received %d GP", delta)
			}
		} else {
			handleMsgMhfReadMercenaryW(idle, &mhfpacket.MsgMhfReadMercenaryW{})
			assertMercenaryAck(t, idle, 0)
			if len(idle.sendPackets) != 0 {
				t.Fatal("notice sent before chat is ready")
			}
			idle.mezChatReady = true
			idle.sendMezLoginNotice()
		}
		if len(idle.sendPackets) != 0 {
			t.Fatalf("character %s received unexpected settlement chat", name)
		}
	}
}

func TestMezWeeklyPostgres(t *testing.T) {
	db := SetupTestDB(t)
	uid := CreateTestUser(t, db, "mez_weekly")
	ids := make([]uint32, 5)
	for i, name := range []string{"First", "Second", "Third", "Fourth", "Missing"} {
		ids[i] = CreateTestCharacter(t, db, uid, name)
	}
	now := time.Now()
	start := mezWeekStart(now).Add(-mezWeek)
	play := func(idx, stage int, score interface{}, when time.Time, cancelled bool) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO mezfes_plays(character_id,event_id,ticket_kind,stage_id,points,raw_score,scored_at,cancelled)
			VALUES($1,1,0,$2,1,$3,$4,$5)`, ids[idx], stage, score, when, cancelled); err != nil {
			t.Fatal(err)
		}
	}
	for _, stage := range []int{463, 464, 465, 466, 467, 468, 469} {
		play(0, stage, 150, start.Add(time.Minute), false)
		play(0, stage, 10, start, false)
		play(1, stage, 150, start.Add(2*time.Minute), false)
		play(2, stage, 20, start, false)
		play(3, stage, 0, start, false)
		play(4, stage, nil, start, false)
		play(3, stage, 900, start.Add(mezWeek), false)
		play(3, stage, 700, start, true)
	}
	for i, want := range []int{150000, 95000, 65000, 35000, 35000} {
		s := &Session{server: &Server{db: db}, charID: ids[i], userID: uid}
		ctx := context.Background()
		if i == 0 {
			balance, rows, err := s.creditMezWeek(ctx, now, want-1)
			if err != errMezWalletFull || balance != 0 || len(rows) != 0 {
				t.Fatalf("live wallet cap: %d %v %v", balance, rows, err)
			}
			if _, err = db.Exec("UPDATE characters SET gcp=$1 WHERE id=$2", mezWalletCap, ids[i]); err != nil {
				t.Fatal(err)
			}
			balance, rows, err = s.creditMezWeek(ctx, now, want)
			if err != errMezWalletFull || balance != mezWalletCap || len(rows) != 0 {
				t.Fatalf("login wallet cap: %d %v %v", balance, rows, err)
			}
			if _, err = db.Exec("UPDATE characters SET gcp=0 WHERE id=$1", ids[i]); err != nil {
				t.Fatal(err)
			}
			// A later import into a closed round must not change its standings.
			play(4, 465, 999, start, false)
		}
		if i == 4 {
			balance, rows, err := s.creditMezWeek(ctx, start.Add(2*mezWeek), mezMaxWeeklyGP)
			if err != nil || balance != 0 || len(rows) != 0 {
				t.Fatalf("expired round: %d %v %v", balance, rows, err)
			}
		}
		balance, rows, err := s.creditMezWeek(ctx, now, mezMaxWeeklyGP)
		if err != nil || balance != want || len(rows) != 7 {
			t.Fatalf("hunter %d: %d %+v %v", i, balance, rows, err)
		}
		balance, rows, err = s.creditMezWeek(ctx, now, mezMaxWeeklyGP)
		if err != nil || balance != want || len(rows) != 0 {
			t.Fatalf("duplicate %d: %d %+v %v", i, balance, rows, err)
		}
	}
}
