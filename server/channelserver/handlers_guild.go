package channelserver

import (
	"sort"
	"time"

	"erupe-ce/common/byteframe"
	"erupe-ce/common/mhfcourse"
	"erupe-ce/common/mhfitem"
	cfg "erupe-ce/config"

	ps "erupe-ce/common/pascalstring"
	"erupe-ce/network/mhfpacket"
	"go.uber.org/zap"
)

func handleMsgMhfCreateGuild(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfCreateGuild)
	if !s.validateNameInput("guild", pkt.Name) {
		bf := byteframe.NewByteFrame()
		bf.WriteUint32(0x01010101)
		doAckSimpleFail(s, pkt.AckHandle, bf.Data())
		return
	}

	guildId, err := s.server.guildRepo.Create(s.charID, pkt.Name)

	if err != nil {
		bf := byteframe.NewByteFrame()

		// No reasoning behind these values other than they cause a 'failed to create'
		// style message, it's better than nothing for now.
		bf.WriteUint32(0x01010101)

		doAckSimpleFail(s, pkt.AckHandle, bf.Data())
		return
	}

	bf := byteframe.NewByteFrame()

	bf.WriteUint32(uint32(guildId))

	doAckSimpleSucceed(s, pkt.AckHandle, bf.Data())
}

func handleMsgMhfArrangeGuildMember(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfArrangeGuildMember)

	guild, err := s.server.guildRepo.GetByID(pkt.GuildID)

	if err != nil || guild == nil {
		s.logger.Error(
			"failed to respond to ArrangeGuildMember message",
			zap.Uint32("charID", s.charID),
		)
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}

	if guild.ReturnType != 0 || guild.LeaderCharID != s.charID {
		s.logger.Error("non leader attempting to rearrange guild members!",
			zap.Uint32("charID", s.charID),
			zap.Uint32("guildID", guild.ID),
		)
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}

	err = s.server.guildRepo.ArrangeCharacters(guild.ID, pkt.CharIDs)

	if err != nil {
		s.logger.Error(
			"failed to respond to ArrangeGuildMember message",
			zap.Uint32("charID", s.charID),
			zap.Uint32("guildID", guild.ID),
		)
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}

	doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
}

func handleMsgMhfEnumerateGuildMember(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfEnumerateGuildMember)

	var guild *Guild
	var err error

	if pkt.GuildID > 0 {
		guild, err = s.server.guildRepo.GetByID(pkt.GuildID)
	} else {
		guild, err = s.server.guildRepo.GetByCharID(s.charID)
	}

	if guild != nil && guild.ReturnType == 0 {
		isApplicant, appErr := s.server.guildRepo.HasApplication(guild.ID, s.charID)
		if appErr != nil {
			s.logger.Warn("Failed to check guild application status", zap.Error(appErr))
		}
		if isApplicant {
			doAckBufSucceed(s, pkt.AckHandle, make([]byte, 2))
			return
		}
	}

	if guild == nil && s.prevGuildID > 0 {
		guild, err = s.server.guildRepo.GetByID(s.prevGuildID)
	}

	if err != nil {
		s.logger.Warn("failed to retrieve guild sending no result message")
		doAckBufSucceed(s, pkt.AckHandle, make([]byte, 2))
		return
	} else if guild == nil {
		doAckBufSucceed(s, pkt.AckHandle, make([]byte, 2))
		return
	}
	if guild.ReturnType != 0 {
		if _, reason, err := resolveGuildMemberAccess(s, guild.ID); err != nil || reason != "" {
			doAckBufSucceed(s, pkt.AckHandle, make([]byte, 2))
			return
		}
	}

	// Lazy daily RP rollover: move rp_today → rp_yesterday at noon
	midday := TimeMidnight().Add(12 * time.Hour)
	if TimeAdjusted().Before(midday) {
		midday = midday.Add(-24 * time.Hour)
	}
	if guild.RPResetAt.Before(midday) {
		if err := s.server.guildRepo.RolloverDailyRP(guild.ID, midday); err != nil {
			s.logger.Error("Failed to rollover guild daily RP", zap.Error(err))
		}
	}

	guildMembers, err := s.server.guildRepo.GetMembers(guild.ID, false)

	if err != nil {
		s.logger.Error("failed to retrieve guild")
		doAckBufFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}

	var alliance *GuildAlliance
	if guild.ReturnType == 0 && guild.AllianceID != 0 {
		alliance, err = s.server.guildRepo.GetAllianceByID(guild.AllianceID)
		if err != nil {
			s.logger.Error("Failed to get alliance data", zap.Error(err))
			doAckBufFail(s, pkt.AckHandle, make([]byte, 4))
			return
		}
	}

	bf := byteframe.NewByteFrame()

	bf.WriteUint16(uint16(len(guildMembers)))

	sort.Slice(guildMembers[:], func(i, j int) bool {
		return guildMembers[i].OrderIndex < guildMembers[j].OrderIndex
	})

	for _, member := range guildMembers {
		bf.WriteUint32(member.CharID)
		bf.WriteUint16(member.HR)
		if s.server.erupeConfig.RealClientMode >= cfg.G10 {
			bf.WriteUint16(member.GR)
		}
		if s.server.erupeConfig.RealClientMode < cfg.ZZ {
			// Magnet Spike crash workaround
			bf.WriteUint16(0)
		} else {
			bf.WriteUint16(member.WeaponID)
		}
		if member.WeaponType == 1 || member.WeaponType == 5 || member.WeaponType == 10 { // If weapon is ranged
			bf.WriteUint8(7)
		} else {
			bf.WriteUint8(6)
		}
		bf.WriteUint16(member.OrderIndex)
		bf.WriteBool(member.AvoidLeadership)
		ps.Uint8(bf, member.Name, true)
	}

	for _, member := range guildMembers {
		bf.WriteUint32(member.LastLogin)
	}

	if guild.AllianceID > 0 && alliance != nil {
		bf.WriteUint16(alliance.TotalMembers - uint16(len(guildMembers)))
		if guild.ID != alliance.ParentGuildID {
			mems, err := s.server.guildRepo.GetMembers(alliance.ParentGuildID, false)
			if err != nil {
				s.logger.Error("Failed to get parent guild members for alliance", zap.Error(err))
				doAckBufFail(s, pkt.AckHandle, make([]byte, 4))
				return
			}
			for _, m := range mems {
				bf.WriteUint32(m.CharID)
			}
		}
		if guild.ID != alliance.SubGuild1ID {
			mems, err := s.server.guildRepo.GetMembers(alliance.SubGuild1ID, false)
			if err != nil {
				s.logger.Error("Failed to get sub guild 1 members for alliance", zap.Error(err))
				doAckBufFail(s, pkt.AckHandle, make([]byte, 4))
				return
			}
			for _, m := range mems {
				bf.WriteUint32(m.CharID)
			}
		}
		if guild.ID != alliance.SubGuild2ID {
			mems, err := s.server.guildRepo.GetMembers(alliance.SubGuild2ID, false)
			if err != nil {
				s.logger.Error("Failed to get sub guild 2 members for alliance", zap.Error(err))
				doAckBufFail(s, pkt.AckHandle, make([]byte, 4))
				return
			}
			for _, m := range mems {
				bf.WriteUint32(m.CharID)
			}
		}
	} else {
		bf.WriteUint16(0)
	}

	for _, member := range guildMembers {
		bf.WriteUint16(member.RPToday)
		bf.WriteUint16(member.RPYesterday)
	}

	doAckBufSucceed(s, pkt.AckHandle, bf.Data())
}

func handleMsgMhfGetGuildManageRight(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfGetGuildManageRight)

	guild, _ := s.server.guildRepo.GetByCharID(s.charID)
	if guild == nil || s.prevGuildID != 0 {
		var err error
		guild, err = s.server.guildRepo.GetByID(s.prevGuildID)
		s.prevGuildID = 0
		if guild == nil || err != nil {
			doAckBufSucceed(s, pkt.AckHandle, make([]byte, 4))
			return
		}
	}

	if guild.ReturnType != 0 {
		if _, reason, err := resolveGuildMemberAccess(s, guild.ID); err != nil || reason != "" {
			doAckBufSucceed(s, pkt.AckHandle, make([]byte, 4))
			return
		}
	}
	bf := byteframe.NewByteFrame()
	bf.WriteUint32(uint32(guild.MemberCount))
	members, err := s.server.guildRepo.GetMembers(guild.ID, false)
	if err != nil {
		s.logger.Error("Failed to get guild members for manage right", zap.Error(err))
		doAckBufSucceed(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	for _, member := range members {
		bf.WriteUint32(member.CharID)
		bf.WriteBool(guild.ReturnType == 0 && member.Recruiter)
		bf.WriteBytes(make([]byte, 3))
	}
	doAckBufSucceed(s, pkt.AckHandle, bf.Data())
}

func handleMsgMhfGetUdGuildMapInfo(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfGetUdGuildMapInfo)
	if s.server.erupeConfig.RealClientMode == cfg.ZZ {
		handleDivaMapQuery(s, pkt.AckHandle, false)
		return
	}
	doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
}

func handleMsgMhfGetGuildTargetMemberNum(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfGetGuildTargetMemberNum)

	var guild *Guild
	var err error

	if pkt.GuildID == 0x0 {
		guild, err = s.server.guildRepo.GetByCharID(s.charID)
	} else {
		guild, err = s.server.guildRepo.GetByID(pkt.GuildID)
	}

	if err != nil || guild == nil || guild.MemberCount == 0 {
		doAckBufSucceed(s, pkt.AckHandle, []byte{0x00, 0x00, 0x00, 0x02})
		return
	}
	if guild.ReturnType != 0 {
		if _, reason, err := resolveGuildMemberAccess(s, guild.ID); err != nil || reason != "" {
			doAckBufSucceed(s, pkt.AckHandle, []byte{0x00, 0x00, 0x00, 0x02})
			return
		}
	}

	bf := byteframe.NewByteFrame()

	bf.WriteUint16(0x0)
	bf.WriteUint16(guild.MemberCount - 1)

	doAckBufSucceed(s, pkt.AckHandle, bf.Data())
}

func handleMsgMhfEnumerateGuildItem(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfEnumerateGuildItem)
	guildID, reason, lookupErr := resolveGuildMemberAccess(s, pkt.GuildID)
	if lookupErr != nil {
		s.logger.Error("Failed to establish guild membership for item enumeration", zap.Error(lookupErr))
		doAckBufFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	if reason != "" {
		s.recordSecurityAudit("unauthorized_guild_item_access", "warning", "rejected", map[string]interface{}{
			"action": "enumerate", "requested_guild_id": pkt.GuildID, "reason": reason,
		})
		doAckBufFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	items := guildGetItems(s, guildID)
	bf := byteframe.NewByteFrame()
	bf.WriteBytes(mhfitem.SerializeWarehouseItems(items))
	doAckBufSucceed(s, pkt.AckHandle, bf.Data())
}

func handleMsgMhfUpdateGuildItem(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfUpdateGuildItem)
	guildID, reason, lookupErr := resolveGuildMemberAccess(s, pkt.GuildID)
	if lookupErr != nil {
		s.logger.Error("Failed to establish guild membership for item update", zap.Error(lookupErr))
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	if reason != "" {
		s.recordSecurityAudit("unauthorized_guild_item_access", "warning", "rejected", map[string]interface{}{
			"action": "update", "requested_guild_id": pkt.GuildID, "reason": reason,
		})
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}

	// Same row-locked read-modify-write as the union box. A guild box is reachable
	// by every member at once, so this races without any multi-boxing.
	err := s.server.guildRepo.UpdateItemBox(guildID, func(current []byte) []byte {
		merged := mhfitem.DiffItemStacks(mhfitem.DeserializeWarehouseItems(current), pkt.UpdatedItems)
		return mhfitem.SerializeWarehouseItems(merged)
	})
	if err != nil {
		s.logger.Error("Failed to update guild item box", zap.Error(err), zap.Uint32("guildID", guildID))
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
}

// resolveGuildMemberAccess returns the character's actual guild ID. A zero ID in
// the packet means "my guild"; applicants and requests naming another guild
// cannot act on member-only guild state. Repository failures are returned
// separately so they are not mislabeled as unauthorized activity.
func resolveGuildMemberAccess(s *Session, requestedGuildID uint32) (uint32, string, error) {
	membership, err := s.server.guildRepo.GetCharacterMembership(s.charID)
	if err != nil {
		return 0, "", err
	}
	if membership == nil {
		return 0, "not_a_guild_member", nil
	}
	if membership.IsApplicant {
		return 0, "guild_applicant_not_member", nil
	}
	if requestedGuildID != 0 && requestedGuildID != membership.GuildID {
		return 0, "requested_guild_not_owned", nil
	}
	return membership.GuildID, "", nil
}

func handleMsgMhfUpdateGuildIcon(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfUpdateGuildIcon)

	guild, err := s.server.guildRepo.GetByID(pkt.GuildID)

	if err != nil || guild == nil {
		s.logger.Error("Failed to get guild info for icon update", zap.Error(err))
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}

	characterInfo, err := s.server.guildRepo.GetCharacterMembership(s.charID)
	if err != nil {
		s.logger.Error("Failed to get character guild data for icon update", zap.Error(err))
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}

	reason := ""
	switch {
	case characterInfo == nil:
		reason = "not_a_guild_member"
	case characterInfo.IsApplicant:
		reason = "guild_applicant_not_member"
	case characterInfo.GuildID != pkt.GuildID:
		reason = "requested_guild_not_owned"
	case guild.ReturnType != 0:
		reason = "temporary_guild"
	case !characterInfo.IsSubLeader() && !characterInfo.IsLeader:
		reason = "insufficient_role"
	}
	if reason != "" {
		s.logger.Warn(
			"unauthorized character attempting to update guild icon",
			zap.Uint32("guildID", guild.ID),
			zap.Uint32("charID", s.charID),
			zap.String("reason", reason),
		)
		s.recordSecurityAudit("unauthorized_guild_icon_update", "warning", "rejected", map[string]interface{}{
			"requested_guild_id": pkt.GuildID,
			"reason":             reason,
		})
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}

	icon := &GuildIcon{}

	icon.Parts = make([]GuildIconPart, len(pkt.IconParts))

	for i, p := range pkt.IconParts {
		icon.Parts[i] = GuildIconPart{
			Index:    p.Index,
			ID:       p.ID,
			Page:     p.Page,
			Size:     p.Size,
			Rotation: p.Rotation,
			Red:      p.Red,
			Green:    p.Green,
			Blue:     p.Blue,
			PosX:     p.PosX,
			PosY:     p.PosY,
		}
	}

	guild.Icon = icon

	err = s.server.guildRepo.Save(guild)

	if err != nil {
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}

	doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
}

func handleMsgMhfReadGuildcard(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfReadGuildcard)

	resp := byteframe.NewByteFrame()
	resp.WriteUint32(0)
	resp.WriteUint32(0)
	resp.WriteUint32(0)
	resp.WriteUint32(0)
	resp.WriteUint32(0)
	resp.WriteUint32(0)
	resp.WriteUint32(0)
	resp.WriteUint32(0)

	doAckBufSucceed(s, pkt.AckHandle, resp.Data())
}

func handleMsgMhfEntryRookieGuild(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfEntryRookieGuild)

	// pkt.Unk==0: fresh rookie entering a rookie guild (return_type=1).
	// pkt.Unk>=1: returning player entering a comeback/return guild (return_type=2).
	returnType := uint8(1)
	nameTemplate := s.I18n().guild.rookieGuildName
	if pkt.Unk >= 1 {
		returnType = 2
		nameTemplate = s.I18n().guild.returnGuildName
	}

	// The client already confirmed leaving the old clan, leadership handover,
	// and disbanding if nobody remains (mhfpac offsets 1605028 / 1605036).
	// Keep all those changes in the same transaction as the destination join.
	guildID, err := s.server.guildRepo.JoinReturnGuild(s.charID, returnType, nameTemplate)
	if err != nil {
		s.logger.Error("failed to enter temporary guild",
			zap.Uint32("charID", s.charID),
			zap.Uint8("returnType", returnType),
			zap.Error(err),
		)
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}

	// Follow-up guild UI requests may arrive before INFO_GUILD refreshes the
	// session's last-viewed guild. Do not let them reuse the former guild ID.
	s.prevGuildID = guildID
	bf := byteframe.NewByteFrame()
	bf.WriteUint32(guildID)
	doAckSimpleSucceed(s, pkt.AckHandle, bf.Data())
}

func handleMsgMhfUpdateForceGuildRank(s *Session, p mhfpacket.MHFPacket) {} // stub: unimplemented

func handleMsgMhfGenerateUdGuildMap(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfGenerateUdGuildMap)
	if s.server.erupeConfig.RealClientMode == cfg.ZZ {
		handleDivaMapQuery(s, pkt.AckHandle, true)
		return
	}
	doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
}

func handleMsgMhfUpdateGuild(s *Session, p mhfpacket.MHFPacket) {} // stub: unimplemented

func handleMsgMhfSetGuildManageRight(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfSetGuildManageRight)

	actor, err := s.server.guildRepo.GetCharacterMembership(s.charID)
	if err != nil {
		s.logger.Error("Failed to get guild membership for manage right update",
			zap.Uint32("charID", s.charID),
			zap.Error(err),
		)
		doAckBufFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	if actor == nil || actor.CharID != s.charID || actor.IsApplicant || actor.ReturnType != 0 {
		s.logger.Warn("non-member attempted to update guild manage right",
			zap.Uint32("charID", s.charID),
			zap.Uint32("targetCharID", pkt.CharID),
		)
		doAckBufFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}

	target, err := s.server.guildRepo.GetCharacterMembership(pkt.CharID)
	if err != nil {
		s.logger.Error("Failed to get target guild membership for manage right update",
			zap.Uint32("charID", s.charID),
			zap.Uint32("targetCharID", pkt.CharID),
			zap.Error(err),
		)
		doAckBufFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	if target == nil || target.CharID != pkt.CharID || target.IsApplicant || target.GuildID != actor.GuildID {
		s.logger.Warn("attempted to update guild manage right for a non-member",
			zap.Uint32("charID", s.charID),
			zap.Uint32("guildID", actor.GuildID),
			zap.Uint32("targetCharID", pkt.CharID),
		)
		doAckBufFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}

	if err := s.server.guildRepo.SetRecruiter(actor.GuildID, s.charID, pkt.CharID, pkt.Allowed); err != nil {
		s.logger.Error("Failed to update guild manage right",
			zap.Uint32("charID", s.charID),
			zap.Uint32("guildID", actor.GuildID),
			zap.Uint32("targetCharID", pkt.CharID),
			zap.Error(err),
		)
		doAckBufFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	doAckBufSucceed(s, pkt.AckHandle, make([]byte, 4))
}

func monthlyCourseGift(t uint8) (courseID, quantity uint16) {
	switch t {
	case 1:
		return 27, 50 // HLRenewing
	case 2:
		return 28, 20 // EXRenewing
	default:
		return 0, 0
	}
}

// monthlyCourseGiftPeriodStart takes the server's UTC+9 time and returns the most recent first-of-month noon.
func monthlyCourseGiftPeriodStart(now time.Time) time.Time {
	start := time.Date(now.Year(), now.Month(), 1, 12, 0, 0, 0, now.Location())
	if now.Before(start) {
		start = start.AddDate(0, -1, 0)
	}
	return start
}

func handleMsgMhfCheckMonthlyItem(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfCheckMonthlyItem)
	var response [4]byte
	if pkt.Type == 0 {
		claimed, err := s.server.stampRepo.GetMonthlyClaimed(s.charID, "monthly")
		if err == nil && !claimed.Before(TimeMonthStart()) {
			response[3] = 1
		}
	} else if courseID, _ := monthlyCourseGift(pkt.Type); courseID != 0 {
		if !mhfcourse.CourseExists(courseID, s.courses) {
			doAckSimpleFail(s, pkt.AckHandle, response[:])
			return
		}
		claimed, err := s.server.stampRepo.HasMonthlyCourseGift(s.userID, courseID, monthlyCourseGiftPeriodStart(TimeAdjusted()))
		if err != nil {
			s.logger.Error("Failed to check monthly course gift", zap.Error(err))
			doAckSimpleFail(s, pkt.AckHandle, response[:])
			return
		}
		if claimed {
			response[3] = 1
		}
	}
	doAckSimpleSucceed(s, pkt.AckHandle, response[:])
}

func handleMsgMhfAcquireMonthlyItem(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfAcquireMonthlyItem)
	var response [4]byte
	if pkt.Unk0 == 0 {
		if err := s.server.stampRepo.SetMonthlyClaimed(s.charID, "monthly", TimeAdjusted()); err != nil {
			s.logger.Error("Failed to set monthly item claimed", zap.Error(err))
		}
	} else if courseID, quantity := monthlyCourseGift(pkt.Unk0); courseID != 0 {
		if !mhfcourse.CourseExists(courseID, s.courses) {
			doAckSimpleFail(s, pkt.AckHandle, response[:])
			return
		}
		granted, err := s.server.stampRepo.ClaimMonthlyCourseGift(s.userID, s.charID, courseID, quantity, monthlyCourseGiftPeriodStart(TimeAdjusted()))
		if err != nil {
			s.logger.Error("Failed to claim monthly course gift", zap.Error(err))
		}
		if err != nil || !granted {
			doAckSimpleFail(s, pkt.AckHandle, response[:])
			return
		}
	}
	doAckSimpleSucceed(s, pkt.AckHandle, response[:])
}

func handleMsgMhfEnumerateInvGuild(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfEnumerateInvGuild)
	stubEnumerateNoResults(s, pkt.AckHandle)
}

func handleMsgMhfOperationInvGuild(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfOperationInvGuild)
	doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
}

func handleMsgMhfUpdateGuildcard(s *Session, p mhfpacket.MHFPacket) {} // stub: unimplemented

// guildGetItems reads and parses the guild item box.
func guildGetItems(s *Session, guildID uint32) []mhfitem.MHFItemStack {
	data, err := s.server.guildRepo.GetItemBox(guildID)
	if err != nil {
		s.logger.Error("Failed to get guild item box", zap.Error(err))
		return nil
	}
	return mhfitem.DeserializeWarehouseItems(data)
}
