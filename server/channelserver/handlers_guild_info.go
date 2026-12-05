package channelserver

import (
	"sort"
	"strings"
	"time"

	"erupe-ce/common/byteframe"
	ps "erupe-ce/common/pascalstring"
	"erupe-ce/common/stringsupport"
	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"

	"go.uber.org/zap"
)

// Guild sentinel and cost constants
const (
	guildNotJoinedSentinel = uint32(0xFFFFFFFF)
	guildRoomMaxRP         = uint32(55000)
)

func handleMsgMhfInfoGuild(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfInfoGuild)

	var guild *Guild
	var err error

	if pkt.GuildID > 0 {
		guild, err = s.server.guildRepo.GetByID(pkt.GuildID)
	} else {
		guild, err = s.server.guildRepo.GetByCharID(s.charID)
	}

	if err == nil && guild != nil {
		characterGuildData, err := s.server.guildRepo.GetCharacterMembership(s.charID)
		ownGuild := characterGuildData != nil && !characterGuildData.IsApplicant && characterGuildData.GuildID == guild.ID
		if err != nil || (guild.ReturnType != 0 && !ownGuild) {
			doAckBufSucceed(s, pkt.AckHandle, make([]byte, 5))
			return
		}
		s.prevGuildID = guild.ID

		// These fields use raw uint8 byte lengths, without a NUL terminator.
		// A varchar(255) comment can exceed 255 CP949 bytes when it contains
		// Hangul, including values imported directly into the database.
		guildName := stringsupport.TruncateCP949(stringsupport.UTF8ToSJIS(guild.Name), 255)
		guildComment := stringsupport.TruncateCP949(stringsupport.UTF8ToSJIS(guild.Comment), 255)
		guildLeaderName := stringsupport.TruncateCP949(stringsupport.UTF8ToSJIS(guild.LeaderName), 255)

		characterJoinedAt := guildNotJoinedSentinel

		if characterGuildData != nil && characterGuildData.JoinedAt != nil {
			characterJoinedAt = uint32(characterGuildData.JoinedAt.Unix())
		}

		bf := byteframe.NewByteFrame()
		mode := s.server.erupeConfig.RealClientMode

		bf.WriteUint32(guild.ID)
		bf.WriteUint32(guild.LeaderCharID)
		bf.WriteUint16(guild.Rank(mode))
		bf.WriteUint16(guild.MemberCount)

		bf.WriteUint8(guild.MainMotto)
		bf.WriteUint8(guild.SubMotto)

		// Unk appears to be static
		bf.WriteUint8(0)
		bf.WriteUint8(0)
		bf.WriteUint8(0)
		bf.WriteUint8(0)
		bf.WriteUint8(0)
		bf.WriteUint8(0)

		flags := uint8(0)
		if !guild.Recruiting || guild.ReturnType != 0 {
			flags |= 0x01
		}
		//if guild.Suspended {
		//	flags |= 0x02
		//}
		bf.WriteUint8(flags)

		if characterGuildData == nil || characterGuildData.IsApplicant {
			bf.WriteUint16(0)
		} else if guild.ReturnType == 0 && guild.LeaderCharID == s.charID {
			bf.WriteUint16(1)
		} else {
			bf.WriteUint16(2)
		}

		bf.WriteUint32(uint32(guild.CreatedAt.Unix()))
		bf.WriteUint32(characterJoinedAt)
		bf.WriteUint8(uint8(len(guildName)))
		bf.WriteUint8(uint8(len(guildComment)))
		bf.WriteUint8(uint8(5)) // Length of unknown string below
		bf.WriteUint8(uint8(len(guildLeaderName)))
		bf.WriteBytes(guildName)
		bf.WriteBytes(guildComment)
		festivalColor := guild.FestivalColor
		if guild.ReturnType != 0 {
			festivalColor = FestivalColorNone
		}
		bf.WriteInt8(int8(FestivalColorCodes[festivalColor]))
		bf.WriteUint32(guild.rankPoints(mode))
		bf.WriteBytes(guildLeaderName)
		bf.WriteUint32(0) // Unk
		// Type 1 targets the removed rookie camp and crashes modern clients.
		// Expose legacy rookie guilds as returning guilds too; never send 1.
		guildType := uint8(0)
		if guild.ReturnType > 0 {
			guildType = 2
		}
		bf.WriteUint8(guildType) // 0=ordinary, 2=returning
		bf.WriteBool(divaGuildSpecialHall(s, guild.ID, characterGuildData))
		bf.WriteUint8(2)
		bf.WriteUint8(2)
		bf.WriteUint32(guild.EventRP) // Skipped if last byte is <2?
		writeGuildPugiInfo(bf, guild, mode)

		limit := uint8(returnGuildMemberLimit)
		if guild.ReturnType == 0 {
			limits := s.server.erupeConfig.GameplayOptions.ClanMemberLimits
			limit = limits[0][1]
			for _, j := range limits {
				if guild.Rank(mode) >= uint16(j[0]) {
					limit = j[1]
				}
			}
			limit = min(100, limit)
		}
		bf.WriteUint8(limit)

		bf.WriteUint32(guildRoomMaxRP)
		bf.WriteUint32(uint32(guild.RoomExpiry.Unix()))
		bf.WriteUint16(guild.RoomRP)
		bf.WriteUint16(0) // Ignored

		var allianceID uint32
		if guild.ReturnType == 0 {
			allianceID = guild.AllianceID
		}
		// The client shows a pending request when an alliance is present but
		// the player's guild is absent from its membership list.
		if guild.ReturnType == 0 && ownGuild && allianceID == 0 {
			allianceID, err = s.server.guildRepo.GetPendingAllianceID(guild.ID)
			if err != nil {
				s.logger.Error("Failed to get pending alliance", zap.Error(err), zap.Uint32("guildID", guild.ID))
			}
		}
		var alliance *GuildAlliance
		if allianceID > 0 {
			alliance, err = s.server.guildRepo.GetAllianceByID(allianceID)
			if err != nil || alliance == nil {
				bf.WriteUint32(0) // Error or missing alliance
			} else {
				bf.WriteUint32(alliance.ID)
				bf.WriteUint32(uint32(alliance.CreatedAt.Unix()))
				bf.WriteUint16(alliance.TotalMembers)
				bf.WriteUint8(0) // Ignored
				bf.WriteBool(!alliance.Recruiting)
				ps.Uint16(bf, alliance.Name, true)
				bf.WriteUint8(alliance.guildCount())
				bf.WriteUint32(alliance.ParentGuildID)
				bf.WriteUint32(0) // Unk1
				if alliance.ParentGuildID == guild.ID {
					bf.WriteUint16(1)
				} else {
					bf.WriteUint16(0)
				}
				bf.WriteUint16(alliance.ParentGuild.Rank(s.server.erupeConfig.RealClientMode))
				bf.WriteUint16(alliance.ParentGuild.MemberCount)
				ps.Uint16(bf, alliance.ParentGuild.Name, true)
				ps.Uint16(bf, alliance.ParentGuild.LeaderName, true)
				if alliance.SubGuild1ID > 0 {
					bf.WriteUint32(alliance.SubGuild1ID)
					bf.WriteUint32(0) // Unk1
					if alliance.SubGuild1ID == guild.ID {
						bf.WriteUint16(1)
					} else {
						bf.WriteUint16(0)
					}
					bf.WriteUint16(alliance.SubGuild1.Rank(s.server.erupeConfig.RealClientMode))
					bf.WriteUint16(alliance.SubGuild1.MemberCount)
					ps.Uint16(bf, alliance.SubGuild1.Name, true)
					ps.Uint16(bf, alliance.SubGuild1.LeaderName, true)
				}
				if alliance.SubGuild2ID > 0 {
					bf.WriteUint32(alliance.SubGuild2ID)
					bf.WriteUint32(0) // Unk1
					if alliance.SubGuild2ID == guild.ID {
						bf.WriteUint16(1)
					} else {
						bf.WriteUint16(0)
					}
					bf.WriteUint16(alliance.SubGuild2.Rank(s.server.erupeConfig.RealClientMode))
					bf.WriteUint16(alliance.SubGuild2.MemberCount)
					ps.Uint16(bf, alliance.SubGuild2.Name, true)
					ps.Uint16(bf, alliance.SubGuild2.LeaderName, true)
				}
			}
		} else {
			bf.WriteUint32(0) // No alliance
		}

		var applicants []*GuildMember
		if guild.ReturnType == 0 {
			applicants, err = s.server.guildRepo.GetMembers(guild.ID, true)
		}
		if err != nil || (characterGuildData != nil && !characterGuildData.CanRecruit()) {
			bf.WriteUint16(0)
		} else {
			bf.WriteUint16(uint16(len(applicants)))
			for _, applicant := range applicants {
				bf.WriteUint32(applicant.CharID)
				bf.WriteUint32(0)
				bf.WriteUint16(applicant.HR)
				if s.server.erupeConfig.RealClientMode >= cfg.G10 {
					bf.WriteUint16(applicant.GR)
				}
				ps.Uint8(bf, applicant.Name, true)
			}
		}

		type Activity struct {
			Pass uint8
			Unk1 uint8
			Unk2 uint8
		}
		activity := []Activity{
			// 1,0,0 = ok
			// 0,0,0 = ng
		}
		bf.WriteUint8(uint8(len(activity)))
		for _, info := range activity {
			bf.WriteUint8(info.Pass)
			bf.WriteUint8(info.Unk1)
			bf.WriteUint8(info.Unk2)
		}

		var allianceApplicants []Guild
		if ownGuild && characterGuildData.IsLeader && alliance != nil && alliance.ParentGuildID == guild.ID {
			allianceApplicants, err = s.server.guildRepo.ListAllianceApplicants(alliance.ID)
			if err != nil {
				s.logger.Error("Failed to list alliance applicants", zap.Error(err), zap.Uint32("allianceID", alliance.ID))
				allianceApplicants = nil
			}
		}
		bf.WriteUint8(uint8(len(allianceApplicants)))
		for _, applicant := range allianceApplicants {
			bf.WriteUint32(applicant.ID)
			bf.WriteUint32(applicant.LeaderCharID)
			bf.WriteUint16(0)
			bf.WriteUint16(applicant.Rank(s.server.erupeConfig.RealClientMode))
			bf.WriteUint16(applicant.MemberCount)
			ps.Uint16(bf, applicant.Name, true)
			ps.Uint16(bf, applicant.LeaderName, true)
		}

		if guild.Icon != nil {
			iconParts := guild.Icon.Parts
			if len(iconParts) > 255 {
				s.logger.Warn("Guild icon part count exceeds protocol limit",
					zap.Int("parts", len(iconParts)),
					zap.Uint32("guildID", guild.ID))
				iconParts = iconParts[:255]
			}
			bf.WriteUint8(uint8(len(iconParts)))

			for _, p := range iconParts {
				bf.WriteUint16(p.Index)
				bf.WriteUint16(p.ID)
				bf.WriteUint8(p.Page)
				bf.WriteUint8(p.Size)
				bf.WriteUint8(p.Rotation)
				bf.WriteUint8(p.Red)
				bf.WriteUint8(p.Green)
				bf.WriteUint8(p.Blue)
				bf.WriteUint16(p.PosX)
				bf.WriteUint16(p.PosY)
			}
		} else {
			bf.WriteUint8(0)
		}
		bf.WriteUint8(0) // Unk

		doAckBufSucceed(s, pkt.AckHandle, bf.Data())
	} else {
		doAckBufSucceed(s, pkt.AckHandle, make([]byte, 5))
	}
}

func writeGuildPugiInfo(bf *byteframe.ByteFrame, guild *Guild, mode cfg.Mode) {
	if guild.ReturnType != 0 {
		// Keep the empty string and outfit fields in their original wire positions.
		guild = &Guild{}
	}
	ps.Uint8(bf, guild.PugiName1, true)
	ps.Uint8(bf, guild.PugiName2, true)
	ps.Uint8(bf, guild.PugiName3, true)
	bf.WriteUint8(guild.PugiOutfit1)
	bf.WriteUint8(guild.PugiOutfit2)
	bf.WriteUint8(guild.PugiOutfit3)
	if mode >= cfg.Z1 {
		bf.WriteUint8(guild.DivaPugiOutfit1)
		bf.WriteUint8(guild.DivaPugiOutfit2)
		bf.WriteUint8(guild.DivaPugiOutfit3)
	}
	bf.WriteUint32(guild.PugiOutfits)
}

func divaGuildSpecialHall(s *Session, guildID uint32, member *GuildMember) bool {
	mode := s.server.erupeConfig.DebugOptions.DivaOverride
	if s.server.erupeConfig.RealClientMode != cfg.ZZ || (mode != -1 && mode != 3) ||
		member == nil || member.IsApplicant || member.JoinedAt == nil || member.GuildID != guildID {
		return false
	}
	repo, ok := s.server.divaRepo.(DivaSpecialHallRepository)
	if !ok {
		return false
	}
	if _, err := s.divaEvent(); err != nil {
		s.logger.Warn("Failed to resolve Diva special hall event", zap.Error(err))
		return false
	}
	// Read the database clock after acquiring entitlement locks; a delayed
	// request must not retain the previous welcome period's entry flag.
	earned, err := repo.GetDivaSpecialHall(s.charID, guildID, time.Time{})
	if err != nil {
		s.logger.Warn("Failed to read Diva special hall entitlement", zap.Error(err))
		return false
	}
	return earned
}

func handleMsgMhfEnumerateGuild(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfEnumerateGuild)

	var guilds []*Guild
	var alliances []*GuildAlliance
	var err error

	if pkt.Type <= 8 {
		var tempGuilds []*Guild
		tempGuilds, err = s.server.guildRepo.ListAll()
		if err == nil {
			switch pkt.Type {
			case mhfpacket.ENUMERATE_GUILD_TYPE_GUILD_NAME:
				searchName := stringsupport.SJISToUTF8Lossy(pkt.Data2.ReadNullTerminatedBytes())
				for _, guild := range tempGuilds {
					if strings.Contains(guild.Name, searchName) {
						guilds = append(guilds, guild)
					}
				}
			case mhfpacket.ENUMERATE_GUILD_TYPE_LEADER_NAME:
				searchName := stringsupport.SJISToUTF8Lossy(pkt.Data2.ReadNullTerminatedBytes())
				for _, guild := range tempGuilds {
					if strings.Contains(guild.LeaderName, searchName) {
						guilds = append(guilds, guild)
					}
				}
			case mhfpacket.ENUMERATE_GUILD_TYPE_LEADER_ID:
				CID := pkt.Data1.ReadUint32()
				for _, guild := range tempGuilds {
					if guild.LeaderCharID == CID {
						guilds = append(guilds, guild)
					}
				}
			case mhfpacket.ENUMERATE_GUILD_TYPE_ORDER_MEMBERS:
				if pkt.Sorting {
					sort.Slice(tempGuilds, func(i, j int) bool {
						return tempGuilds[i].MemberCount > tempGuilds[j].MemberCount
					})
				} else {
					sort.Slice(tempGuilds, func(i, j int) bool {
						return tempGuilds[i].MemberCount < tempGuilds[j].MemberCount
					})
				}
				guilds = tempGuilds
			case mhfpacket.ENUMERATE_GUILD_TYPE_ORDER_REGISTRATION:
				if pkt.Sorting {
					sort.Slice(tempGuilds, func(i, j int) bool {
						return tempGuilds[i].CreatedAt.Unix() > tempGuilds[j].CreatedAt.Unix()
					})
				} else {
					sort.Slice(tempGuilds, func(i, j int) bool {
						return tempGuilds[i].CreatedAt.Unix() < tempGuilds[j].CreatedAt.Unix()
					})
				}
				guilds = tempGuilds
			case mhfpacket.ENUMERATE_GUILD_TYPE_ORDER_RANK:
				if pkt.Sorting {
					sort.Slice(tempGuilds, func(i, j int) bool {
						return tempGuilds[i].RankRP > tempGuilds[j].RankRP
					})
				} else {
					sort.Slice(tempGuilds, func(i, j int) bool {
						return tempGuilds[i].RankRP < tempGuilds[j].RankRP
					})
				}
				guilds = tempGuilds
			case mhfpacket.ENUMERATE_GUILD_TYPE_MOTTO:
				mainMotto := uint8(pkt.Data1.ReadUint16())
				subMotto := uint8(pkt.Data1.ReadUint16())
				for _, guild := range tempGuilds {
					if guild.MainMotto == mainMotto && guild.SubMotto == subMotto {
						guilds = append(guilds, guild)
					}
				}
			case mhfpacket.ENUMERATE_GUILD_TYPE_RECRUITING:
				recruitingMotto := uint8(pkt.Data1.ReadUint16())
				for _, guild := range tempGuilds {
					if guild.MainMotto == recruitingMotto {
						guilds = append(guilds, guild)
					}
				}
			}
		}
	}

	if pkt.Type > 8 {
		var tempAlliances []*GuildAlliance
		tempAlliances, err = s.server.guildRepo.ListAlliances()
		switch pkt.Type {
		case mhfpacket.ENUMERATE_ALLIANCE_TYPE_ALLIANCE_NAME:
			searchName := stringsupport.SJISToUTF8Lossy(pkt.Data2.ReadNullTerminatedBytes())
			for _, alliance := range tempAlliances {
				if strings.Contains(alliance.Name, searchName) {
					alliances = append(alliances, alliance)
				}
			}
		case mhfpacket.ENUMERATE_ALLIANCE_TYPE_LEADER_NAME:
			searchName := stringsupport.SJISToUTF8Lossy(pkt.Data2.ReadNullTerminatedBytes())
			for _, alliance := range tempAlliances {
				if strings.Contains(alliance.ParentGuild.LeaderName, searchName) {
					alliances = append(alliances, alliance)
				}
			}
		case mhfpacket.ENUMERATE_ALLIANCE_TYPE_LEADER_ID:
			CID := pkt.Data1.ReadUint32()
			for _, alliance := range tempAlliances {
				if alliance.ParentGuild.LeaderCharID == CID {
					alliances = append(alliances, alliance)
				}
			}
		case mhfpacket.ENUMERATE_ALLIANCE_TYPE_ORDER_MEMBERS:
			if pkt.Sorting {
				sort.Slice(tempAlliances, func(i, j int) bool {
					return tempAlliances[i].TotalMembers > tempAlliances[j].TotalMembers
				})
			} else {
				sort.Slice(tempAlliances, func(i, j int) bool {
					return tempAlliances[i].TotalMembers < tempAlliances[j].TotalMembers
				})
			}
			alliances = tempAlliances
		case mhfpacket.ENUMERATE_ALLIANCE_TYPE_ORDER_REGISTRATION:
			if pkt.Sorting {
				sort.Slice(tempAlliances, func(i, j int) bool {
					return tempAlliances[i].CreatedAt.Unix() > tempAlliances[j].CreatedAt.Unix()
				})
			} else {
				sort.Slice(tempAlliances, func(i, j int) bool {
					return tempAlliances[i].CreatedAt.Unix() < tempAlliances[j].CreatedAt.Unix()
				})
			}
			alliances = tempAlliances
		}
	}

	if err != nil || (guilds == nil && alliances == nil) {
		stubEnumerateNoResults(s, pkt.AckHandle)
		return
	}

	bf := byteframe.NewByteFrame()

	if pkt.Type > 8 {
		hasNextPage := false
		if len(alliances) > 10 {
			hasNextPage = true
			alliances = alliances[:10]
		}
		bf.WriteUint16(uint16(len(alliances)))
		bf.WriteBool(hasNextPage)
		for _, alliance := range alliances {
			bf.WriteUint32(alliance.ID)
			bf.WriteUint32(alliance.ParentGuild.LeaderCharID)
			bf.WriteUint16(alliance.TotalMembers)
			bf.WriteUint16(0x0000)
			if alliance.SubGuild1ID == 0 && alliance.SubGuild2ID == 0 {
				bf.WriteUint16(1)
			} else if alliance.SubGuild1ID > 0 && alliance.SubGuild2ID == 0 || alliance.SubGuild1ID == 0 && alliance.SubGuild2ID > 0 {
				bf.WriteUint16(2)
			} else {
				bf.WriteUint16(3)
			}
			bf.WriteUint32(uint32(alliance.CreatedAt.Unix()))
			ps.Uint8(bf, alliance.Name, true)
			ps.Uint8(bf, alliance.ParentGuild.LeaderName, true)
			bf.WriteUint8(0x01) // Unk
			bf.WriteBool(!alliance.Recruiting)
		}
	} else {
		hasNextPage := false
		if len(guilds) > 10 {
			hasNextPage = true
			guilds = guilds[:10]
		}
		bf.WriteUint16(uint16(len(guilds)))
		bf.WriteBool(hasNextPage)
		for _, guild := range guilds {
			bf.WriteUint32(guild.ID)
			bf.WriteUint32(guild.LeaderCharID)
			bf.WriteUint16(guild.MemberCount)
			bf.WriteUint16(0x0000) // Unk
			bf.WriteUint16(guild.Rank(s.server.erupeConfig.RealClientMode))
			bf.WriteUint32(uint32(guild.CreatedAt.Unix()))
			ps.Uint8(bf, guild.Name, true)
			ps.Uint8(bf, guild.LeaderName, true)
			bf.WriteUint8(0x01) // Unk
			bf.WriteBool(!guild.Recruiting)
		}
	}

	doAckBufSucceed(s, pkt.AckHandle, bf.Data())
}
