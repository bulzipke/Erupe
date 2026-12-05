package channelserver

import (
	"database/sql"
	"errors"
	"sort"
	"time"

	"erupe-ce/common/byteframe"
	ps "erupe-ce/common/pascalstring"
	"erupe-ce/common/token"
	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"

	"go.uber.org/zap"
)

func handleMsgMhfSaveMezfesData(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfSaveMezfesData)
	var prev []byte
	if s.server.mezFesPlayRepo != nil {
		var err error
		if prev, err = s.server.charRepo.LoadColumn(s.charID, "mezfes"); err != nil {
			s.logger.Warn("MezFes play log: load previous save failed", zap.Error(err))
		}
	}
	saveCharacterData(s, pkt.AckHandle, "mezfes", pkt.RawDataPayload, 4096)
	s.recordMezFesPlay(prev, pkt.RawDataPayload)
}

func handleMsgMhfLoadMezfesData(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfLoadMezfesData)
	loadCharacterData(s, pkt.AckHandle, "mezfes",
		[]byte{0x00, 0x00, 0x00, 0x00, 0x02, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00})
}

// Festa timing constants (all values in seconds)
const (
	festaVotingDuration = 9000    // 150 min voting window
	festaRewardDuration = 1240200 // ~14.35 days reward period
	festaEventLifespan  = 2977200 // ~34.5 days total event window
)

func generateFestaTimestamps(s *Session, start uint32, debug bool) []uint32 {
	timestamps := make([]uint32, 5)
	midnight := TimeMidnight()
	if debug && start <= 3 {
		midnight := uint32(midnight.Unix())
		switch start {
		case 1:
			timestamps[0] = midnight
			timestamps[1] = timestamps[0] + secsPerWeek
			timestamps[2] = timestamps[1] + secsPerWeek
			timestamps[3] = timestamps[2] + festaVotingDuration
			timestamps[4] = timestamps[3] + festaRewardDuration
		case 2:
			timestamps[0] = midnight - secsPerWeek
			timestamps[1] = midnight
			timestamps[2] = timestamps[1] + secsPerWeek
			timestamps[3] = timestamps[2] + festaVotingDuration
			timestamps[4] = timestamps[3] + festaRewardDuration
		case 3:
			timestamps[0] = midnight - 2*secsPerWeek
			timestamps[1] = midnight - secsPerWeek
			timestamps[2] = midnight
			timestamps[3] = timestamps[2] + festaVotingDuration
			timestamps[4] = timestamps[3] + festaRewardDuration
		}
		return timestamps
	}
	var err error
	start, err = s.server.festaService.EnsureActiveEvent(start, TimeAdjusted(), midnight.Add(24*time.Hour))
	if err != nil {
		s.logger.Error("Failed to ensure active festa event", zap.Error(err))
	}
	timestamps[0] = start
	timestamps[1] = timestamps[0] + secsPerWeek
	timestamps[2] = timestamps[1] + secsPerWeek
	timestamps[3] = timestamps[2] + festaVotingDuration
	timestamps[4] = timestamps[3] + festaRewardDuration
	return timestamps
}

// FestaTrial represents a festa trial/challenge entry.
type FestaTrial struct {
	ID        uint32        `db:"id"`
	Objective uint16        `db:"objective"`
	GoalID    uint32        `db:"goal_id"`
	TimesReq  uint16        `db:"times_req"`
	Locale    uint16        `db:"locale_req"`
	Reward    uint16        `db:"reward"`
	Monopoly  FestivalColor `db:"monopoly"`
	Unk       uint16        `db:"unk"` // Native team eligibility rule for bonus trials.
}

// FestaReward represents a festa reward entry.
type FestaReward struct {
	Unk0     uint8
	Unk1     uint8
	ItemType uint16
	Quantity uint16
	ItemID   uint16
	MinHR    uint16 // Minimum Hunter Rank to receive this reward
	MinSR    uint16 // Minimum Skill Rank (max across weapon types) to receive this reward
	MinGR    uint8  // Minimum G Rank to receive this reward
}

func handleMsgMhfInfoFesta(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfInfoFesta)
	bf := byteframe.NewByteFrame()

	const festaIDSentinel = uint32(0xDEADBEEF)
	id, start := festaIDSentinel, uint32(0)
	repo := s.server.festaRepo
	events, err := repo.GetFestaEvents()
	if err != nil {
		s.logger.Error("Failed to query festa schedule", zap.Error(err))
	} else {
		for _, e := range events {
			id = e.ID
			start = e.StartTime
		}
	}

	var timestamps []uint32
	if s.server.erupeConfig.DebugOptions.FestaOverride >= 0 {
		if s.server.erupeConfig.DebugOptions.FestaOverride == 0 {
			doAckBufSucceed(s, pkt.AckHandle, make([]byte, 4))
			return
		}
		timestamps = generateFestaTimestamps(s, uint32(s.server.erupeConfig.DebugOptions.FestaOverride), true)
	} else {
		if _, ok := repo.(FestaEventLifecycleRepository); ok {
			var event FestaEvent
			event, repo, err = s.festaContext()
			if err != nil {
				s.logger.Error("Failed to resolve Festa schedule", zap.Error(err))
				doAckBufFail(s, pkt.AckHandle, nil)
				return
			}
			id, timestamps = event.ID, event.timestamps()
		} else {
			timestamps = generateFestaTimestamps(s, start, false)
		}
	}

	now := TimeAdjusted()
	if timestamps[0] > uint32(now.Unix()) {
		doAckBufSucceed(s, pkt.AckHandle, make([]byte, 4))
		return
	}

	blueSouls, err := repo.GetTeamSouls("blue")
	if err != nil {
		s.logger.Error("Failed to get blue souls", zap.Error(err))
	}
	redSouls, err := repo.GetTeamSouls("red")
	if err != nil {
		s.logger.Error("Failed to get red souls", zap.Error(err))
	}
	gathering := now.Unix() >= int64(timestamps[1]) && now.Unix() < int64(timestamps[2])
	real, scoped := repo.(*FestaRepository)
	scoped = scoped && real.eventID != nil
	var secrets []FestaTrial
	if scoped && gathering && s.server.erupeConfig.RealClientMode >= cfg.ZZ {
		cutoff, slot, both := festaSecretWindow(now)
		if !cutoff.IsZero() && now.Unix() >= int64(timestamps[1])+8*3600 {
			cutoff = time.Unix(max(cutoff.Unix(), int64(timestamps[1])), 0)
			blueSouls, redSouls, err = real.festaTeamTotalsAt(cutoff)
			if err != nil {
				s.logger.Error("Failed to read festa secret tally", zap.Error(err))
				doAckBufFail(s, pkt.AckHandle, nil)
				return
			}
			secrets = festaSecretTrials(id, slot, both, blueSouls == redSouls)
		}
	}

	bf.WriteUint32(id)
	for _, timestamp := range timestamps {
		bf.WriteUint32(timestamp)
	}
	bf.WriteUint32(uint32(now.Unix()))
	bf.WriteUint8(festaMonopolyCount)
	ps.Uint8(bf, "", false)
	bf.WriteUint32(0)
	bf.WriteUint32(blueSouls)
	bf.WriteUint32(redSouls)

	trials, err := repo.GetTrialsWithMonopoly(gathering && festaMonopolyWindow(now))
	if err != nil {
		s.logger.Error("Failed to query festa trials", zap.Error(err))
	}
	trials = append(trials, secrets...)
	// em106 (Odibatorasu) is the last monster added in Forward.5; skip trials
	// referencing monsters or items that don't exist in that version.
	if s.server.erupeConfig.RealClientMode <= cfg.F5 {
		filtered := trials[:0]
		for _, t := range trials {
			if (t.Objective == 1 || t.Objective == 2 || t.Objective == 3) && t.GoalID > 106 {
				continue
			}
			if t.Objective == 4 && t.GoalID > 6430 {
				continue
			}
			filtered = append(filtered, t)
		}
		trials = filtered
	}
	bf.WriteUint16(uint16(len(trials)))
	for _, trial := range trials {
		bf.WriteUint32(trial.ID)
		bf.WriteUint16(trial.Objective)
		bf.WriteUint32(trial.GoalID)
		bf.WriteUint16(trial.TimesReq)
		bf.WriteUint16(trial.Locale)
		bf.WriteUint16(trial.Reward)
		bf.WriteInt16(FestivalColorCodes[trial.Monopoly])
		if s.server.erupeConfig.RealClientMode >= cfg.F4 { // Not in S6.0
			bf.WriteUint16(trial.Unk)
		}
	}

	rewards := festaMainRewards()

	// Item 7011 does not exist before G1 — filter it to prevent client crashes.
	if s.server.erupeConfig.RealClientMode <= cfg.F5 {
		filtered := rewards[:0]
		for _, r := range rewards {
			if r.ItemType == 7 && r.ItemID == 7011 {
				continue
			}
			filtered = append(filtered, r)
		}
		rewards = filtered
	}

	bf.WriteUint16(uint16(len(rewards)))
	for _, reward := range rewards {
		bf.WriteUint8(reward.Unk0)
		bf.WriteUint8(reward.Unk1)
		bf.WriteUint16(reward.ItemType)
		bf.WriteUint16(reward.Quantity)
		bf.WriteUint16(reward.ItemID)
		// Confirmed present in G3 via Wii U disassembly of import_festa_info
		if s.server.erupeConfig.RealClientMode >= cfg.G3 {
			bf.WriteUint16(reward.MinHR)
			bf.WriteUint16(reward.MinSR)
			bf.WriteUint8(reward.MinGR)
		}
	}
	if s.server.erupeConfig.RealClientMode <= cfg.G61 {
		bf.WriteUint16(uint16(min(s.server.erupeConfig.GameplayOptions.MaximumFP, 0xFFFF)))
	} else {
		bf.WriteUint32(s.server.erupeConfig.GameplayOptions.MaximumFP)
	}
	bf.WriteUint16(festaFPPercent)

	bf.WriteUint16(4)
	for i := uint16(0); i < 4; i++ {
		ranking, err := repo.GetTopGuildForTrial(i + 1)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			s.logger.Error("Failed to get festa trial ranking", zap.Error(err))
		}
		bf.WriteUint32(ranking.GuildID)
		bf.WriteUint16(i + 1)
		bf.WriteInt16(FestivalColorCodes[ranking.Team])
		ps.Uint8(bf, ranking.GuildName, true)
	}
	bf.WriteUint16(7)
	for i := uint16(0); i < 7; i++ {
		offset := secsPerDay * uint32(i)
		ranking, err := repo.GetTopGuildInWindow(timestamps[1]+offset, timestamps[1]+offset+secsPerDay)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			s.logger.Error("Failed to get festa daily ranking", zap.Error(err))
		}
		bf.WriteUint32(ranking.GuildID)
		bf.WriteUint16(i + 1)
		bf.WriteInt16(FestivalColorCodes[ranking.Team])
		ps.Uint8(bf, ranking.GuildName, true)
	}

	bf.WriteUint32(festaSoulGoal(1500)) // Clan goal for the personal FP bonus.
	// Final bonus rates
	for _, original := range [...]uint32{5000, 2000, 1000, 100} {
		bf.WriteUint32(festaSoulGoal(original))
	}
	bf.WriteUint16(300) // 300% bonus
	bf.WriteUint16(200) // 200% bonus
	bf.WriteUint16(150) // 150% bonus
	bf.WriteUint16(100) // Normal rate
	bf.WriteUint16(50)  // 50% penalty

	if s.server.erupeConfig.RealClientMode >= cfg.G52 {
		ps.Uint16(bf, "", false)
	}
	doAckBufSucceed(s, pkt.AckHandle, bf.Data())
}

func festaCurrentGuild(s *Session) *Guild {
	guild, err := s.server.guildRepo.GetByCharID(s.charID)
	if err != nil || guild == nil || guild.ReturnType != 0 {
		return nil
	}
	applicant, err := s.server.guildRepo.HasApplication(guild.ID, s.charID)
	if err != nil {
		s.logger.Warn("Failed to check guild application status", zap.Error(err))
	}
	if applicant {
		return nil
	}
	return guild
}

// state festa (U)ser
func handleMsgMhfStateFestaU(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfStateFestaU)
	event, repo, contextErr := s.festaContext()
	if contextErr != nil || (event.Continuous && pkt.FestaID != event.ID) {
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	real, scoped := repo.(*FestaRepository)
	if scoped && real.eventID != nil && event.phase(TimeAdjusted()) == 4 {
		if _, err := real.festaMainPrizeGuild(real.db, s.charID); err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				s.logger.Error("Failed to read festa reward guild", zap.Error(err))
			}
			doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
			return
		}
	} else if festaCurrentGuild(s) == nil {
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	souls, err := repo.GetCharSouls(s.charID)
	if err != nil {
		s.logger.Error("Failed to get festa user souls", zap.Error(err))
	}
	claimed := repo.HasClaimedMainPrize(s.charID)
	bf := byteframe.NewByteFrame()
	bf.WriteUint32(souls)
	if !claimed {
		bf.WriteBool(true)
		bf.WriteBool(false)
	} else {
		bf.WriteBool(false)
		bf.WriteBool(true)
	}
	doAckBufSucceed(s, pkt.AckHandle, bf.Data())
}

// state festa (G)uild
func handleMsgMhfStateFestaG(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfStateFestaG)
	event, repo, err := s.festaContext()
	if err != nil || (event.Continuous && pkt.FestaID != event.ID) {
		doAckBufFail(s, pkt.AckHandle, nil)
		return
	}
	real, scoped := repo.(*FestaRepository)
	scoped = scoped && real.eventID != nil
	rewardPhase := scoped && event.phase(TimeAdjusted()) == 4
	var guildID, souls uint32
	if rewardPhase {
		guildID, err = real.festaMainPrizeGuild(real.db, s.charID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			s.logger.Error("Failed to read festa reward guild", zap.Error(err))
			doAckBufFail(s, pkt.AckHandle, nil)
			return
		}
	} else if guild := festaCurrentGuild(s); guild != nil {
		guildID, souls = guild.ID, guild.Souls
	}
	resp := byteframe.NewByteFrame()
	if guildID == 0 {
		resp.WriteUint32(0)
		resp.WriteInt32(0)
		resp.WriteInt32(-1)
		resp.WriteInt32(0)
		resp.WriteInt32(0)
		doAckBufSucceed(s, pkt.AckHandle, resp.Data())
		return
	}
	participants, rank, result := uint32(1), uint32(1), uint32(1)
	fpBonus := uint32(1)
	if scoped {
		var team FestivalColor
		souls, participants, rank, team, err = real.festaGuildStanding(guildID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			s.logger.Error("Failed to read festa guild standing", zap.Error(err))
			doAckBufFail(s, pkt.AckHandle, nil)
			return
		}
		result = 0
		if rank != 0 && rewardPhase {
			blue, red, err := real.festaTeamTotalsAt(time.Unix(int64(event.timestamps()[2]), 0))
			if err != nil {
				s.logger.Error("Failed to read festa final tally", zap.Error(err))
				doAckBufFail(s, pkt.AckHandle, nil)
				return
			}
			result = festaRewardResult(team, rank, blue, red)
			if s.server.erupeConfig.RealClientMode >= cfg.ZZ && result != 0 {
				bonus, err := real.festaPersonalRewardBonus(s.charID, s.server.erupeConfig.GameplayOptions.MaximumFP)
				if err != nil {
					s.logger.Error("Failed to calculate personal festa FP bonus", zap.Error(err))
					doAckBufFail(s, pkt.AckHandle, nil)
					return
				}
				fpBonus = festaFPBonusPresent | bonus
			}
		}
	}
	resp.WriteUint32(souls)
	resp.WriteUint32(participants)
	resp.WriteUint32(rank)
	resp.WriteUint32(fpBonus)
	resp.WriteUint32(result)
	doAckBufSucceed(s, pkt.AckHandle, resp.Data())
}

func handleMsgMhfEnumerateFestaMember(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfEnumerateFestaMember)
	if _, _, err := s.festaContext(); err != nil {
		doAckBufFail(s, pkt.AckHandle, nil)
		return
	}
	guild, err := s.server.guildRepo.GetByCharID(s.charID)
	if err != nil || guild == nil || guild.ReturnType != 0 {
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	members, err := s.server.guildRepo.GetMembers(guild.ID, false)
	if err != nil {
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	sort.Slice(members, func(i, j int) bool {
		return members[i].Souls > members[j].Souls
	})
	var validMembers []*GuildMember
	for _, member := range members {
		if member.Souls > 0 {
			validMembers = append(validMembers, member)
		}
	}
	bf := byteframe.NewByteFrame()
	bf.WriteUint16(uint16(len(validMembers)))
	bf.WriteUint16(0) // Unk
	for _, member := range validMembers {
		bf.WriteUint32(member.CharID)
		if s.server.erupeConfig.RealClientMode <= cfg.Z1 {
			bf.WriteUint16(uint16(member.Souls))
			bf.WriteUint16(0)
		} else {
			bf.WriteUint32(member.Souls)
		}
	}
	doAckBufSucceed(s, pkt.AckHandle, bf.Data())
}

func handleMsgMhfVoteFesta(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfVoteFesta)
	event, repo, err := s.festaContext()
	if err == nil && event.Continuous && pkt.FestaID != event.ID {
		err = errFestaRoundChanged
	}
	if err == nil && event.Continuous {
		_, reason, lookupErr := resolveGuildMemberAccess(s, pkt.GuildID)
		if reason != "" || lookupErr != nil {
			doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
			return
		}
	}
	if err == nil {
		err = repo.VoteTrial(s.charID, pkt.TrialID)
	}
	if err != nil {
		s.logger.Error("Failed to update festa trial vote", zap.Error(err))
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
}

func handleMsgMhfEntryFesta(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfEntryFesta)
	_, repo, err := s.festaContext()
	if err != nil {
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	guildID, reason, lookupErr := resolveGuildMemberAccess(s, 0)
	if lookupErr != nil {
		s.logger.Error("Failed to establish guild membership for festa entry", zap.Error(lookupErr))
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	if reason != "" {
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	team := uint32(token.RNG.Intn(2))
	teamName := "blue"
	if team == 1 {
		teamName = "red"
	}
	if err := repo.RegisterGuild(guildID, teamName); err != nil {
		s.logger.Error("Failed to register guild for festa", zap.Error(err))
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	bf := byteframe.NewByteFrame()
	bf.WriteUint32(team)
	doAckSimpleSucceed(s, pkt.AckHandle, bf.Data())
}

func handleMsgMhfChargeFesta(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfChargeFesta)
	event, repo, err := s.festaContext()
	if err != nil || (event.Continuous && pkt.FestaID != event.ID) {
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	guildID, reason, lookupErr := resolveGuildMemberAccess(s, pkt.GuildID)
	if lookupErr != nil {
		s.logger.Error("Failed to establish guild membership for festa submission", zap.Error(lookupErr))
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	if reason != "" {
		s.recordSecurityAudit("unauthorized_guild_point_claim", "warning", "rejected", map[string]interface{}{
			"point_kind": "festa_souls", "requested_guild_id": pkt.GuildID, "reason": reason,
		})
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	if err := NewFestaService(repo, s.logger).SubmitSouls(s.charID, guildID, pkt.Souls); err != nil {
		s.logger.Error("Failed to submit festa souls", zap.Error(err))
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
}

func handleMsgMhfAcquireFesta(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfAcquireFesta)
	event, repo, err := s.festaContext()
	if err == nil && event.Continuous && pkt.FestaID != event.ID {
		err = errFestaRoundChanged
	}
	if err == nil {
		err = repo.ClaimPrize(0, s.charID)
	}
	if err != nil {
		s.logger.Error("Failed to accept festa prize", zap.Error(err))
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
}

func handleMsgMhfAcquireFestaPersonalPrize(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfAcquireFestaPersonalPrize)
	repo, err := s.festaPrizeRepo("personal")
	if err == nil {
		err = repo.ClaimGoalPrize(pkt.PrizeID, s.charID, "personal")
	}
	if err != nil {
		s.logger.Error("Failed to accept festa personal prize", zap.Error(err))
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
}

func handleMsgMhfAcquireFestaIntermediatePrize(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfAcquireFestaIntermediatePrize)
	repo, err := s.festaPrizeRepo("guild")
	if err == nil {
		err = repo.ClaimGoalPrize(pkt.PrizeID, s.charID, "guild")
	}
	if err != nil {
		s.logger.Error("Failed to accept festa intermediate prize", zap.Error(err))
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
}

// Prize represents a festa prize entry.
type Prize struct {
	ID       uint32 `db:"id"`
	Tier     uint32 `db:"tier"`
	SoulsReq uint32 `db:"souls_req"`
	ItemID   uint32 `db:"item_id"`
	NumItem  uint32 `db:"num_item"`
	Claimed  int    `db:"claimed"`
}

func writePrizeList(s *Session, pkt mhfpacket.MHFPacket, ackHandle uint32, prizeType string) {
	event, repo, err := s.festaContext()
	if err != nil {
		doAckBufFail(s, ackHandle, nil)
		return
	}
	prizes, err := repo.ListPrizes(s.charID, prizeType)
	if err == nil && event.Continuous {
		if prizeType == "personal" {
			s.festaPersonalOfferEvent.Store(event.ID)
		} else {
			s.festaGuildOfferEvent.Store(event.ID)
		}
	}
	var count uint32
	prizeData := byteframe.NewByteFrame()
	if err != nil {
		s.logger.Error("Failed to query festa prizes", zap.Error(err), zap.String("type", prizeType))
	} else {
		for _, prize := range prizes {
			count++
			prizeData.WriteUint32(prize.ID)
			prizeData.WriteUint32(prize.Tier)
			prizeData.WriteUint32(prize.SoulsReq)
			prizeData.WriteUint32(7) // Unk
			prizeData.WriteUint32(prize.ItemID)
			prizeData.WriteUint32(prize.NumItem)
			prizeData.WriteBool(prize.Claimed > 0)
		}
	}
	bf := byteframe.NewByteFrame()
	bf.WriteUint32(count)
	bf.WriteBytes(prizeData.Data())
	doAckBufSucceed(s, ackHandle, bf.Data())
}

func handleMsgMhfEnumerateFestaPersonalPrize(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfEnumerateFestaPersonalPrize)
	writePrizeList(s, p, pkt.AckHandle, "personal")
}

func handleMsgMhfEnumerateFestaIntermediatePrize(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfEnumerateFestaIntermediatePrize)
	writePrizeList(s, p, pkt.AckHandle, "guild")
}
