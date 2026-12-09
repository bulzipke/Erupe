package channelserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"erupe-ce/common/byteframe"
	"erupe-ce/common/gametime"
	"erupe-ce/common/stringsupport"
	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"
	"github.com/jmoiron/sqlx"
	"go.uber.org/zap"
)

const mezWeek = 7 * 24 * time.Hour
const mezWeeklyRequest uint32 = 0xff4d0000
const mezWeeklyAllRanks uint16 = 0x4000
const mezWeeklyWalletRequest uint32 = 0xff4e0000
const mezWeeklyWideWalletRequest uint32 = 0xff500000
const mezWeeklyWideWalletRoomMask uint32 = 0x0003ffff
const mezWalletCap = 9_999_999
const mezLegacyWalletLimit = 25_000
const mezWalletV3Limit = 45_000
const mezMaxWeeklyGP = 150_000

// mezDailyWindowOp asks for the MezFes event window in effect now. The client
// learns the window only at login; a client that stays on past a ticket reset
// adopts the new event with this reply. Its reply is MZW1, seconds until the
// next event, then event ID, start, end, solo and group ticket allowances.
const mezDailyWindowOp uint16 = 2

// mezDailyWindowMarker in the login wallet reply advertises mezDailyWindowOp.
const mezDailyWindowMarker = "MZD1"

var errMezWalletFull = errors.New("insufficient room for the full MezFes reward")

func mezWeekStart(now time.Time) time.Time {
	local := now.In(time.FixedZone("KST", 9*60*60))
	noon := time.Date(local.Year(), local.Month(), local.Day(), 12, 0, 0, 0, local.Location())
	monday := noon.AddDate(0, 0, -(int(noon.Weekday())+6)%7)
	if local.Before(monday) {
		return monday.Add(-mezWeek)
	}
	return monday
}

// Multiple channels can reach noon together. The winning insert freezes all
// seven games, including empty games, before other transactions see the round.
func settleMezWeek(ctx context.Context, tx *sqlx.Tx, start time.Time) error {
	res, err := tx.ExecContext(ctx, `INSERT INTO mezfes_settlements(week_start)
		SELECT $1::timestamptz WHERE NOT EXISTS (SELECT 1 FROM mezfes_settlements WHERE week_start=$1)
		ON CONFLICT DO NOTHING`, start)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	// Include scoring transactions that were already writing at the cutoff.
	if _, err = tx.ExecContext(ctx, "LOCK TABLE mezfes_plays IN SHARE MODE"); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO mezfes_weekly_awards
		(week_start,character_id,stage_id,place,gp)
		SELECT $1,character_id,stage_id,place,gp FROM mezfes_weekly_standings($1,$2)`, start, start.Add(mezWeek))
	return err
}

type mezAward struct {
	Stage uint16 `db:"stage_id"`
	Place int    `db:"place"`
	GP    int    `db:"gp"`
}

func mezAwardNotice(rows []mezAward) ([]string, int) {
	var total int
	var lines []string
	for _, stage := range [...]uint16{465, 463, 464, 467, 469, 466, 468} {
		for _, r := range rows {
			if r.Stage != stage {
				continue
			}
			total += r.GP
			name := MezFesGameNameKO(stage)
			place := "참가상"
			if r.Place >= 1 && r.Place <= 3 {
				place = fmt.Sprintf("%d위", r.Place)
			}
			marker := "▷"
			if len(lines)%2 == 1 {
				marker = "▶"
			}
			lines = append(lines, fmt.Sprintf(" %s %s%s%s: %d", marker, name,
				strings.Repeat(" ", 18-len(stringsupport.UTF8ToSJIS(name))), place, r.GP))
		}
	}
	if total == 0 {
		return nil, 0
	}
	return append([]string{fmt.Sprintf("메제포르타 페스타 참여로 길드 공헌 포인트를 %d 받았습니다.", total)}, lines...), total
}

// Only the round that ended at the most recent Monday noon is payable.
// Both credit and receipt survive a lost response or simultaneous channel move.
func (s *Session) creditMezWeek(ctx context.Context, now time.Time, room int) (int, []mezAward, error) {
	tx, err := s.server.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	start := mezWeekStart(now).Add(-mezWeek)
	if err = settleMezWeek(ctx, tx, start); err != nil {
		return 0, nil, err
	}
	var balance int
	if err = tx.GetContext(ctx, &balance, `SELECT COALESCE(gcp,0) FROM characters
		WHERE id=$1 AND user_id=$2 AND NOT deleted FOR UPDATE`, s.charID, s.userID); err != nil {
		return 0, nil, err
	}
	var rows []mezAward
	if err = tx.SelectContext(ctx, &rows, `SELECT stage_id, COALESCE(place,0) AS place,gp FROM mezfes_weekly_awards
		WHERE character_id=$1 AND week_start=$2 AND paid_at IS NULL
		AND clock_timestamp() < $3`,
		s.charID, start, start.Add(2*mezWeek)); err != nil {
		return 0, nil, err
	}
	if len(rows) != 0 {
		var total int
		for _, r := range rows {
			total += r.GP
		}
		if total > room || total > mezWalletCap-balance {
			if err = tx.Commit(); err != nil {
				return 0, nil, err
			}
			return balance, nil, errMezWalletFull
		}
		res, err := tx.ExecContext(ctx, `UPDATE mezfes_weekly_awards SET paid_at=clock_timestamp()
			WHERE character_id=$1 AND week_start=$2 AND paid_at IS NULL AND clock_timestamp() < $3`,
			s.charID, start, start.Add(2*mezWeek))
		if err != nil {
			return 0, nil, err
		}
		n, err := res.RowsAffected()
		if err != nil || n != int64(len(rows)) {
			// The round can expire between selection and credit.
			return balance, nil, err
		}
		if err = tx.GetContext(ctx, &balance, `UPDATE characters SET gcp=COALESCE(gcp,0)+$2
			WHERE id=$1 RETURNING gcp`, s.charID, total); err != nil {
			return 0, nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, nil, err
	}
	return balance, rows, nil
}

func (s *Server) runMezSettlements() {
	for {
		now := TimeAdjusted()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		tx, err := s.db.BeginTxx(ctx, nil)
		if err == nil {
			err = settleMezWeek(ctx, tx, mezWeekStart(now).Add(-mezWeek))
			if err == nil {
				err = tx.Commit()
			} else {
				_ = tx.Rollback()
			}
		}
		cancel()
		next := mezWeekStart(now).Add(mezWeek)
		if err != nil {
			s.logger.Warn("MezFes weekly settlement failed", zap.Error(err))
			next = time.Now().Add(time.Minute)
		}
		timer := time.NewTimer(time.Until(next))
		select {
		case <-s.done:
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// mezDailyWindowReply uses the same window as the login responses, so a live
// refresh and a fresh login always agree on the event ID.
func mezDailyWindowReply(g cfg.GameplayOptions, now time.Time) []byte {
	w := gametime.MezFesWindowAt(now, g.MezFesDuration, g.MezFesDailyReset, g.MezFesResetHour)
	b := byteframe.NewByteFrame()
	b.WriteUint32(0x4d5a5731) // MZW1
	b.WriteUint32(uint32(max(1, int64(w.Next)-now.Unix())))
	b.WriteUint32(w.ID)
	b.WriteUint32(w.Start)
	b.WriteUint32(w.End)
	b.WriteUint32(g.MezFesSoloTickets)
	b.WriteUint32(g.MezFesGroupTickets)
	return b.Data()
}

// The initial balance can arrive before the first stage enables chat.
func (s *Session) sendMezLoginNotice() {
	if s.mezChatReady && len(s.mezLoginNotice) != 0 {
		sendServerChatMessages(s, s.mezLoginNotice)
		s.mezLoginNotice = nil
	}
}

// Reuse the buffered request used by other custom in-game listings. A
// read-only booth request does not consume a reward.
func handleMezWeekly(s *Session, p *mhfpacket.MsgMhfEnumerateItem) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b := byteframe.NewByteFrame()
	op := uint16(p.CampaignID)
	now := TimeAdjusted()
	start := mezWeekStart(now)
	family := p.CampaignID & 0xffff0000
	weeklyOp := family == mezWeeklyRequest
	stage := op &^ mezWeeklyAllRanks
	allRanks := op&mezWeeklyAllRanks != 0
	// Wallet room uses 15, 16, or 18 bits depending on the negotiated version.
	walletRoom := -1
	switch {
	case p.CampaignID&^mezWeeklyWideWalletRoomMask == mezWeeklyWideWalletRequest:
		walletRoom = int(p.CampaignID & mezWeeklyWideWalletRoomMask)
	case family == mezWeeklyWalletRequest && op <= mezWalletV3Limit:
		walletRoom = int(op)
	case weeklyOp && op >= 0x8000 && op <= 0x8000+mezLegacyWalletLimit:
		walletRoom = int(op - 0x8000)
	}
	confirm := weeklyOp && op == 1
	if weeklyOp && op == mezDailyWindowOp {
		doAckBufSucceed(s, p.AckHandle, mezDailyWindowReply(s.server.erupeConfig.GameplayOptions, time.Now()))
		return
	}
	b.WriteUint32(0x4d5a5731) // MZW1
	b.WriteUint32(uint32(start.Add(mezWeek).Unix() - now.Unix()))
	var err error
	switch {
	case weeklyOp && stage >= 463 && stage <= 469:
		var rows []struct {
			Name             string
			Score, Place, GP uint32
		}
		// A vacant rank has an empty name. Its reward comes from the same
		// lookup as ranked and participation awards.
		err = s.server.db.SelectContext(ctx, &rows, `SELECT COALESCE(standing.hunter_name,'') AS name,
			COALESCE(standing.score,0) AS score, rank.place, mezfes_weekly_reward($3,rank.place) AS gp
			FROM generate_series(1,3) AS rank(place)
			LEFT JOIN mezfes_weekly_standings($1,$2) AS standing
				ON standing.place=rank.place AND standing.stage_id=$3
			WHERE $4 OR standing.place IS NOT NULL
			ORDER BY rank.place`, start, start.Add(mezWeek), stage, allRanks)
		b.WriteUint32(uint32(len(rows)))
		for _, r := range rows {
			b.WriteUint32(r.Place)
			b.WriteUint32(r.Score)
			b.WriteUint32(r.GP)
			b.WriteBytes(stringsupport.PaddedString(r.Name, 32, true))
		}
		if err == nil {
			var participation uint32
			err = s.server.db.GetContext(ctx, &participation, "SELECT mezfes_weekly_reward($1::smallint,NULL)", stage)
			b.WriteUint32(participation)
		}
	case walletRoom >= 0 && s.mezWalletLoaded:
		if s.mezUnseenGP == 0 {
			var rows []mezAward
			_, rows, err = s.creditMezWeek(ctx, now, walletRoom)
			if errors.Is(err, errMezWalletFull) {
				// Allow a full wallet to collect as soon as spending makes space.
				b = byteframe.NewByteFrame()
				b.WriteUint32(0x4d5a5731)
				b.WriteUint32(5)
				err = nil
			}
			if err == nil {
				s.mezNotice, s.mezUnseenGP = mezAwardNotice(rows)
			}
		}
		b.WriteUint32(uint32(s.mezUnseenGP))
	case confirm && s.mezWalletLoaded:
		s.mezUnseenGP = 0
		b.WriteUint32(0)
	default:
		err = fmt.Errorf("invalid MezFes weekly request")
	}
	if err != nil {
		doAckBufFail(s, p.AckHandle, nil)
		return
	}
	doAckBufSucceed(s, p.AckHandle, b.Data())
	if confirm && len(s.mezNotice) > 0 {
		sendServerChatMessages(s, s.mezNotice)
		s.mezNotice = nil
	}
}
