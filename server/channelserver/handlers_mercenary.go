package channelserver

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"io"
	"time"

	"erupe-ce/common/bfutil"
	"erupe-ce/common/byteframe"
	"erupe-ce/common/stringsupport"
	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"
	"erupe-ce/server/channelserver/compression/deltacomp"
	"erupe-ce/server/channelserver/compression/nullcomp"

	"go.uber.org/zap"
)

func handleMsgMhfLoadPartner(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfLoadPartner)
	loadCharacterData(s, pkt.AckHandle, "partner", make([]byte, 9))
}

func handleMsgMhfSavePartner(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfSavePartner)
	saveCharacterData(s, pkt.AckHandle, "partner", pkt.RawDataPayload, 65536)
}

func handleMsgMhfLoadLegendDispatch(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfLoadLegendDispatch)
	bf := byteframe.NewByteFrame()
	legendDispatch := []struct {
		Unk       uint32
		Timestamp uint32
	}{
		{0, uint32(TimeMidnight().Add(-12 * time.Hour).Unix())},
		{0, uint32(TimeMidnight().Add(12 * time.Hour).Unix())},
		{0, uint32(TimeMidnight().Add(36 * time.Hour).Unix())},
	}
	bf.WriteUint8(uint8(len(legendDispatch)))
	for _, dispatch := range legendDispatch {
		bf.WriteUint32(dispatch.Unk)
		bf.WriteUint32(dispatch.Timestamp)
	}
	doAckBufSucceed(s, pkt.AckHandle, bf.Data())
}

// Hunter Navi buffer sizes per game version
const (
	hunterNaviSizeG8 = 552 // G8+ navi buffer size
	hunterNaviSizeG7 = 280 // G7 and older navi buffer size
)

func handleMsgMhfLoadHunterNavi(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfLoadHunterNavi)
	naviLength := hunterNaviSizeG8
	if s.server.erupeConfig.RealClientMode <= cfg.G7 {
		naviLength = hunterNaviSizeG7
	}
	loadCharacterData(s, pkt.AckHandle, "hunternavi", make([]byte, naviLength))
}

func handleMsgMhfSaveHunterNavi(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfSaveHunterNavi)
	if len(pkt.RawDataPayload) > 4096 {
		s.logger.Warn("HunterNavi payload too large", zap.Int("len", len(pkt.RawDataPayload)))
		doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	saveStart := time.Now()

	s.logger.Debug("Hunter Navi save request",
		zap.Uint32("charID", s.charID),
		zap.Bool("is_diff", pkt.IsDataDiff),
		zap.Int("data_size", len(pkt.RawDataPayload)),
	)

	var dataSize int
	if pkt.IsDataDiff {
		naviLength := hunterNaviSizeG8
		if s.server.erupeConfig.RealClientMode <= cfg.G7 {
			naviLength = hunterNaviSizeG7
		}
		// Load existing save
		data, err := s.server.charRepo.LoadColumn(s.charID, "hunternavi")
		if err != nil {
			s.logger.Error("Failed to load hunternavi",
				zap.Error(err),
				zap.Uint32("charID", s.charID),
			)
		}

		// Check if we actually had any hunternavi data, using a blank buffer if not.
		// This is requried as the client will try to send a diff after character creation without a prior MsgMhfSaveHunterNavi packet.
		if len(data) == 0 {
			data = make([]byte, naviLength)
		}

		// Perform diff and compress it to write back to db
		s.logger.Debug("Applying Hunter Navi diff",
			zap.Uint32("charID", s.charID),
			zap.Int("base_size", len(data)),
			zap.Int("diff_size", len(pkt.RawDataPayload)),
		)
		saveOutput := deltacomp.ApplyDataDiff(pkt.RawDataPayload, data)
		dataSize = len(saveOutput)

		err = s.server.charRepo.SaveColumn(s.charID, "hunternavi", saveOutput)
		if err != nil {
			s.logger.Error("Failed to save hunternavi",
				zap.Error(err),
				zap.Uint32("charID", s.charID),
				zap.Int("data_size", dataSize),
			)
			doAckSimpleSucceed(s, pkt.AckHandle, []byte{0x00, 0x00, 0x00, 0x00})
			return
		}
	} else {
		dumpSaveData(s, pkt.RawDataPayload, "hunternavi")
		dataSize = len(pkt.RawDataPayload)

		// simply update database, no extra processing
		err := s.server.charRepo.SaveColumn(s.charID, "hunternavi", pkt.RawDataPayload)
		if err != nil {
			s.logger.Error("Failed to save hunternavi",
				zap.Error(err),
				zap.Uint32("charID", s.charID),
				zap.Int("data_size", dataSize),
			)
			doAckSimpleSucceed(s, pkt.AckHandle, []byte{0x00, 0x00, 0x00, 0x00})
			return
		}
	}

	saveDuration := time.Since(saveStart)
	s.logger.Info("Hunter Navi saved successfully",
		zap.Uint32("charID", s.charID),
		zap.Bool("was_diff", pkt.IsDataDiff),
		zap.Int("data_size", dataSize),
		zap.Duration("duration", saveDuration),
	)

	doAckSimpleSucceed(s, pkt.AckHandle, []byte{0x00, 0x00, 0x00, 0x00})
}

func handleMsgMhfMercenaryHuntdata(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfMercenaryHuntdata)
	if s.server.erupeConfig.RealClientMode != cfg.ZZ || s.server.mercenaryRepo == nil {
		if pkt.RequestType == 1 {
			doAckBufSucceed(s, pkt.AckHandle, []byte{0})
		} else {
			doAckBufSucceed(s, pkt.AckHandle, nil)
		}
		return
	}
	now := TimeAdjusted()
	switch pkt.RequestType {
	case 1:
		hunts, err := s.server.mercenaryRepo.PreviewMercenaryHunts(s.charID, now)
		if err != nil {
			s.logger.Error("Failed to list mercenary hunts", zap.Error(err))
			doAckBufFail(s, pkt.AckHandle, nil)
			return
		}
		bf := byteframe.NewByteFrame()
		bf.WriteUint8(uint8(len(hunts)))
		for _, hunt := range hunts {
			bf.WriteUint32(uint32(hunt.ID))
			bf.WriteUint32(uint32(hunt.Monster))
		}
		doAckBufSucceed(s, pkt.AckHandle, bf.Data())
	case 0:
		if err := s.server.mercenaryRepo.ClaimMercenaryHunts(s.charID, now); err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				s.logger.Error("Failed to claim mercenary hunts", zap.Error(err))
			}
			doAckSimpleFail(s, pkt.AckHandle, nil)
			return
		}
		doAckSimpleSucceed(s, pkt.AckHandle, nil)
	default:
		doAckSimpleFail(s, pkt.AckHandle, nil)
	}
}

func handleMsgMhfEnumerateMercenaryLog(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfEnumerateMercenaryLog)
	bf := byteframe.NewByteFrame()
	var logs []MercenaryContractLog
	if s.server.mercenaryRepo != nil {
		var err error
		logs, err = s.server.mercenaryRepo.GetMercenaryContractLogs(s.charID)
		if err != nil {
			s.logger.Error("Failed to list mercenary contract history", zap.Error(err))
		}
	}
	bf.WriteUint32(uint32(len(logs)))
	for _, entry := range logs {
		bf.WriteUint32(uint32(entry.When.Unix()))
		bf.WriteBytes(stringsupport.PaddedString(entry.Name, 18, true))
		bf.WriteBool(entry.Initiated)
		bf.WriteUint8(entry.Event)
	}
	doAckBufSucceed(s, pkt.AckHandle, bf.Data())
}

func handleMsgMhfCreateMercenary(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfCreateMercenary)
	id, err := s.server.mercenaryRepo.RegisterRasta(s.charID)
	if err != nil {
		s.logger.Error("Failed to register mercenary", zap.Error(err))
		doAckSimpleFail(s, pkt.AckHandle, nil)
		return
	}
	bf := byteframe.NewByteFrame()
	bf.WriteUint32(id)
	doAckSimpleSucceed(s, pkt.AckHandle, bf.Data())
}

func handleMsgMhfSaveMercenary(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfSaveMercenary)
	divaRewardIDs := s.pendingDivaRewardClaims(26)
	palloneRewardIDs := s.pendingPalloneRewardClaims(palloneGP)
	if len(pkt.MercData) > 65536 {
		s.logger.Warn("Mercenary payload too large", zap.Int("len", len(pkt.MercData)))
		if len(divaRewardIDs) != 0 || len(palloneRewardIDs) != 0 {
			doAckSimpleFail(s, pkt.AckHandle, nil)
			return
		}
		doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	dumpSaveData(s, pkt.MercData, "mercenary")
	// Until the client acknowledges a live credit its absolute uploads still
	// exclude that credit. Apply the offset to ordinary and event saves alike.
	if s.mezUnseenGP > 0 {
		if pkt.GCP > mezWalletCap {
			doAckSimpleFail(s, pkt.AckHandle, nil)
			return
		}
		pkt.GCP = min(pkt.GCP+uint32(s.mezUnseenGP), uint32(mezWalletCap))
	}
	if len(pkt.MercData) >= 4 {
		var rastaID uint32
		if s.server.erupeConfig.RealClientMode != cfg.ZZ {
			// Older clients retain their original loadout format.
			rastaID = byteframe.NewByteFrameFromBytes(pkt.MercData).ReadUint32()
		}
		if err := s.server.charRepo.SaveMercenary(s.charID, pkt.MercData, rastaID); err != nil {
			s.logger.Error("Failed to save mercenary data", zap.Error(err))
			if len(divaRewardIDs) != 0 || len(palloneRewardIDs) != 0 {
				doAckSimpleFail(s, pkt.AckHandle, nil)
				return
			}
		}
	}
	if len(palloneRewardIDs) != 0 {
		store, ok := s.server.charRepo.(PalloneGPRewardSaver)
		if !ok {
			doAckSimpleFail(s, pkt.AckHandle, nil)
			return
		}
		if err := store.UpdateGCPAndPactWithClientRewards(s.charID, pkt.GCP, pkt.PactMercID, divaRewardIDs, palloneRewardIDs); err != nil {
			s.logger.Error("Failed to save Pallone GP and receipts", zap.Error(err))
			doAckSimpleFail(s, pkt.AckHandle, nil)
			return
		}
		s.completePalloneRewardClaims(palloneGP, palloneRewardIDs)
		s.completeDivaRewardClaims(26, divaRewardIDs)
	} else if len(divaRewardIDs) != 0 {
		if err := s.server.charRepo.UpdateGCPAndPactWithDivaRewards(s.charID, pkt.GCP, pkt.PactMercID, divaRewardIDs); err != nil {
			s.logger.Error("Failed to save GP and diva reward receipts", zap.Error(err))
			doAckSimpleFail(s, pkt.AckHandle, nil)
			return
		}
		s.completeDivaRewardClaims(26, divaRewardIDs)
	} else if err := s.server.charRepo.UpdateGCPAndPact(s.charID, pkt.GCP, pkt.PactMercID); err != nil {
		s.logger.Error("Failed to update mercenary GP and escort setting", zap.Error(err))
	}
	doAckSimpleSucceed(s, pkt.AckHandle, []byte{0x00, 0x00, 0x00, 0x00})
}

func handleMsgMhfReadMercenaryW(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfReadMercenaryW)
	bf := byteframe.NewByteFrame()

	pact, escort, err := s.server.mercenaryRepo.GetMercenaryPact(s.charID)
	if err != nil {
		s.logger.Error("Failed to read mercenary contract", zap.Error(err))
	}
	if pact.PactID > 0 {
		bf.WriteUint8(1) // numLends
		bf.WriteUint32(uint32(pact.PactID))
		bf.WriteUint32(pact.CharID)
		bf.WriteBool(escort)
		writeMercenaryContractDates(bf, pact)
		bf.WriteBytes(stringsupport.PaddedString(pact.Name, 18, true))
	} else {
		bf.WriteUint8(0)
	}

	if pkt.Op != 2 && pkt.Op != 5 {
		loans, err := s.server.mercenaryRepo.GetMercenaryLoans(s.charID)
		if err != nil {
			s.logger.Error("Failed to query mercenary loans", zap.Error(err))
		}
		bf.WriteUint8(uint8(len(loans)))
		for _, loan := range loans {
			bf.WriteUint32(uint32(loan.PactID))
			bf.WriteUint32(loan.CharID)
			writeMercenaryContractDates(bf, loan)
			bf.WriteBytes(stringsupport.PaddedString(loan.Name, 18, true))
		}

		if pkt.Op != 1 && pkt.Op != 4 {
			data, dataErr := s.server.charRepo.LoadColumn(s.charID, "savemercenary")
			if dataErr != nil {
				s.logger.Warn("Failed to load savemercenary", zap.Error(dataErr))
			}
			var gcp int
			var gcpErr error
			if !s.mezWalletLoaded && s.server.db != nil && s.userID != 0 && s.server.erupeConfig.RealClientMode == cfg.ZZ {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				var awards []mezAward
				gcp, awards, gcpErr = s.creditMezWeek(ctx, TimeAdjusted(), mezMaxWeeklyGP)
				cancel()
				if gcpErr != nil && gcpErr != errMezWalletFull {
					s.logger.Warn("MezFes login balance unavailable", zap.Error(gcpErr))
					doAckBufFail(s, pkt.AckHandle, nil)
					return
				}
				s.mezWalletLoaded = true
				gcpErr = nil
				s.mezLoginNotice, _ = mezAwardNotice(awards)
				defer s.sendMezLoginNotice()
			} else {
				gcp, gcpErr = readCharacterInt(s, "gcp")
				gcp = max(0, gcp-s.mezUnseenGP)
			}
			if gcpErr != nil {
				s.logger.Warn("Failed to read gcp", zap.Error(gcpErr))
				if s.mezWalletLoaded {
					doAckBufFail(s, pkt.AckHandle, nil)
					return
				}
			}

			if len(data) == 0 {
				bf.WriteBool(false)
			} else {
				bf.WriteBool(true)
				if s.server.erupeConfig.RealClientMode == cfg.ZZ {
					data = nativeMercenaryProfile(data)
				}
				bf.WriteBytes(mercenaryProfile(s, s.charID, data))
			}
			bf.WriteUint32(uint32(gcp))
			// Preserve the native wallet and the existing terminal Rasta markers.
			// The live MezFes window refresh is advertised only with every
			// later marker, which a supporting client matches as one suffix.
			if s.mezWalletLoaded && len(bf.Data())+28 <= 0x400 {
				bf.WriteBytes([]byte(mezDailyWindowMarker))
			}
			if s.mezWalletLoaded && len(bf.Data())+24 <= 0x400 {
				bf.WriteBytes([]byte("MZW4"))
			}
			if s.mezWalletLoaded && len(bf.Data())+20 <= 0x400 {
				bf.WriteBytes([]byte("MZW3"))
			}
			if s.mezWalletLoaded && len(bf.Data())+16 <= 0x400 {
				bf.WriteBytes([]byte("MZW2"))
			}
			if s.mezWalletLoaded && len(bf.Data())+12 <= 0x400 {
				bf.WriteBytes([]byte("MZW1"))
			}
			if s.server.erupeConfig.RealClientMode == cfg.ZZ &&
				len(bf.Data())+len(mercenaryGearVersion) <= 0x400 {
				if len(bf.Data())+len(mercenaryGearVersion)+len(mercenaryAppearanceVersion) <= 0x400 {
					bf.WriteBytes([]byte(mercenaryAppearanceVersion))
				}
				bf.WriteBytes([]byte(mercenaryGearVersion))
			}
		}
	}

	doAckBufSucceed(s, pkt.AckHandle, bf.Data())
}

func writeMercenaryContractDates(bf *byteframe.ByteFrame, pact MercenaryLoan) {
	since := pact.Since.Time
	if !pact.Since.Valid {
		since = TimeAdjusted().Add(-mercenaryContractLock)
	}
	bf.WriteUint32(uint32(since.Unix()))
	bf.WriteUint32(uint32(since.Add(mercenaryContractLock).Unix()))
}

const (
	mercenaryEscortOffset          = 8
	mercenaryNativeSize            = 0x94
	mercenaryGearSize              = 0x38
	mercenaryGearVersion           = "RGE1"
	mercenaryAppearanceVersion     = "RAP1"
	mercenaryAppearanceSize        = 0x10
	mercenaryProfileWithGear       = mercenaryNativeSize + mercenaryGearSize
	mercenaryProfileWithAppearance = mercenaryProfileWithGear + mercenaryAppearanceSize
	// Rasta IDs are positive PostgreSQL int values. ZZ can use the high bit
	// as a request for the optional appearance suffix.
	mercenaryAppearanceRequest uint32 = 1 << 31
)

func mercenaryHasGear(data []byte) bool {
	if len(data) != mercenaryProfileWithGear && len(data) != mercenaryProfileWithAppearance {
		return false
	}
	return string(data[mercenaryNativeSize:mercenaryNativeSize+len(mercenaryGearVersion)]) == mercenaryGearVersion &&
		(len(data) == mercenaryProfileWithGear ||
			string(data[mercenaryProfileWithGear:mercenaryProfileWithGear+len(mercenaryAppearanceVersion)]) == mercenaryAppearanceVersion)
}

// The self lookup has a fixed-layout GP field immediately after the native
// profile. Only the counterpart lookup carries gear in the profile payload.
func nativeMercenaryProfile(data []byte) []byte {
	if mercenaryHasGear(data) {
		return data[:mercenaryNativeSize]
	}
	return data
}

func mercenaryProfile(s *Session, charID uint32, data []byte) []byte {
	if s.server.erupeConfig.RealClientMode != cfg.ZZ || len(nativeMercenaryProfile(data)) != mercenaryNativeSize {
		return data
	}
	rastaID, err := s.server.charRepo.ReadInt(charID, "rasta_id")
	if err != nil {
		s.logger.Warn("Failed to read mercenary profile ID", zap.Error(err))
		return data
	}
	bf := byteframe.NewByteFrame()
	bf.WriteUint32(uint32(rastaID))
	bf.WriteUint32(charID)
	bf.WriteBytes(data[8:])
	return bf.Data()
}

// The equipment menu saves the registered box slot and its metadata with the
// character. Older Rasta profiles can still lack the separate gear suffix.
func mercenaryWithSavedSigils(s *Session, owner uint32, profile []byte) []byte {
	const (
		registeredWeaponSlot = 0x1fdd0
		equipmentBoxOffset   = 0x124
		equipmentBoxSlots    = 4000
		equipmentSize        = 16
		profileWeaponOffset  = 0x2c
		sigilCount           = 3
		sigilSize            = 16
		gearSigilsOffset     = mercenaryNativeSize + 8
	)

	weapon := profile[profileWeaponOffset : profileWeaponOffset+equipmentSize]
	if weapon[0]&1 == 0 || (weapon[1] != 6 && weapon[1] != 7) || binary.BigEndian.Uint16(weapon[2:]) == 0 {
		return profile
	}
	packedSave, err := s.server.charRepo.LoadColumn(owner, "savedata")
	if err != nil {
		return profile
	}
	save, err := nullcomp.DecompressWithLimit(packedSave, saveDataMaxDecompressedPayload)
	if err != nil || len(save) < registeredWeaponSlot+2 {
		return profile
	}
	slot := int(binary.LittleEndian.Uint16(save[registeredWeaponSlot:]))
	if slot >= equipmentBoxSlots {
		return profile
	}
	offset := equipmentBoxOffset + slot*equipmentSize
	item := save[offset : offset+equipmentSize]
	if item[0]&1 == 0 || item[1] != weapon[1] {
		return profile
	}
	// Compare the native registered loadout to the selected item, including its
	// upgrade and decorations. The profile writes integers in network order.
	for field := 2; field < 12; field += 2 {
		if binary.LittleEndian.Uint16(item[field:]) != binary.BigEndian.Uint16(weapon[field:]) {
			return profile
		}
	}
	if binary.LittleEndian.Uint32(item[12:]) != binary.BigEndian.Uint32(weapon[12:]) {
		return profile
	}

	packedPlate, err := s.server.charRepo.LoadColumn(owner, "platedata")
	if err != nil {
		return profile
	}
	plate, err := nullcomp.DecompressWithLimit(packedPlate, plateDataMaxPayload)
	offset = slot * sigilCount * sigilSize
	if err != nil || len(plate) < offset+sigilCount*sigilSize {
		return profile
	}

	var sigils [sigilCount * sigilSize]byte
	hasEffect := false
	for i := 0; i < sigilCount; i++ {
		start := i * sigilSize
		rec := plate[offset+start : offset+start+sigilSize]
		for field := 0; field < 14; field += 2 {
			value := binary.BigEndian.Uint16(rec[field:])
			if field < 6 {
				if value > 0xff {
					return profile
				}
				hasEffect = hasEffect || value != 0
			}
			binary.LittleEndian.PutUint16(sigils[start+field:], value)
		}
		copy(sigils[start+14:], rec[14:])
	}
	if !hasEffect {
		return profile
	}
	out := make([]byte, mercenaryProfileWithGear)
	copy(out, profile)
	copy(out[mercenaryNativeSize:], mercenaryGearVersion)
	copy(out[gearSigilsOffset:], sigils[:])
	return out
}

func handleMsgMhfReadMercenaryM(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfReadMercenaryM)
	data, err := s.server.charRepo.LoadColumn(pkt.CharID, "savemercenary")
	if err != nil {
		s.logger.Warn("Failed to load savemercenary for other character", zap.Error(err))
	}
	if len(data) == 0 {
		doAckBufSucceed(s, pkt.AckHandle, []byte{0})
		return
	}

	profile := mercenaryProfile(s, pkt.CharID, data)
	mercID := pkt.MercID
	if s.server.erupeConfig.RealClientMode == cfg.ZZ {
		acceptsGear := mercID&mercenaryAppearanceRequest != 0
		mercID &^= mercenaryAppearanceRequest
		if acceptsGear && len(profile) == mercenaryNativeSize {
			id := binary.BigEndian.Uint32(profile[:4])
			if id != 0 && (mercID == 0 || mercID == id) && binary.BigEndian.Uint32(profile[4:8]) == pkt.CharID {
				profile = mercenaryWithSavedSigils(s, pkt.CharID, profile)
			}
		}
		if !acceptsGear && len(profile) == mercenaryProfileWithAppearance && mercenaryHasGear(profile) {
			profile = profile[:mercenaryProfileWithGear]
		}
	}
	if s.server.erupeConfig.RealClientMode == cfg.ZZ && s.server.mercenaryRepo != nil &&
		mercID != 0 && pkt.CharID != s.charID &&
		len(nativeMercenaryProfile(profile)) == mercenaryNativeSize &&
		binary.BigEndian.Uint32(profile[:4]) == mercID &&
		binary.BigEndian.Uint32(profile[4:8]) == pkt.CharID {
		pact, escort, err := s.server.mercenaryRepo.GetMercenaryPact(s.charID)
		if err != nil {
			s.logger.Warn("Failed to read mercenary escort setting", zap.Error(err))
			doAckBufFail(s, pkt.AckHandle, nil)
			return
		}
		if pact.PactID == int(mercID) && pact.CharID == pkt.CharID {
			// On a cache miss the native client overwrites the contract's
			// escort byte with this profile byte. Send the borrower's setting.
			resp := byteframe.NewByteFrame()
			resp.WriteBytes(profile[:mercenaryEscortOffset])
			resp.WriteBool(escort)
			resp.WriteBytes(profile[mercenaryEscortOffset+1:])
			profile = resp.Data()
		}
	}
	doAckBufSucceed(s, pkt.AckHandle, profile)
}

func handleMsgMhfContractMercenary(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfContractMercenary)
	owner, borrower := s.charID, pkt.CID
	if pkt.Op == 1 {
		owner, borrower = pkt.CID, s.charID
	}
	now := TimeAdjusted()
	if s.server.mercenaryRepo == nil || pkt.Op > 2 ||
		(pkt.Op == 0 && !s.hasMercenaryConsent(pkt.CID, now)) {
		doAckSimpleFail(s, pkt.AckHandle, nil)
		return
	}
	if err := s.server.mercenaryRepo.ChangeMercenaryPact(owner, borrower, s.charID, pkt.PactMercID, pkt.Op, now); err != nil {
		s.logger.Warn("Mercenary contract change failed", zap.Uint8("op", pkt.Op), zap.Error(err))
		doAckSimpleFail(s, pkt.AckHandle, nil)
		return
	}
	doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
}

func handleMsgMhfLoadOtomoAirou(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfLoadOtomoAirou)
	loadCharacterData(s, pkt.AckHandle, "otomoairou", make([]byte, 10))
}

const maxAirouDecompressedPayload = 1 << 20 // 1 MiB

func handleMsgMhfSaveOtomoAirou(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfSaveOtomoAirou)
	if len(pkt.RawDataPayload) < 2 {
		doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	dumpSaveData(s, pkt.RawDataPayload, "otomoairou")
	decomp, err := nullcomp.DecompressWithLimit(pkt.RawDataPayload[1:], maxAirouDecompressedPayload)
	if err != nil {
		s.logger.Error("Failed to decompress airou", zap.Error(err))
		doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	bf := byteframe.NewByteFrameFromBytes(decomp)
	save := byteframe.NewByteFrame()
	var catsExist uint8
	save.WriteUint8(0)

	cats := bf.ReadUint8()
	for i := 0; i < int(cats); i++ {
		dataLen := bf.ReadUint32()
		if dataLen < 5 || uint64(dataLen) > uint64(len(bf.DataFromCurrent())) {
			s.logger.Warn("Invalid airou entry length", zap.Uint32("length", dataLen))
			doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
			return
		}
		catID := bf.ReadUint32()
		isNewCat := catID == 0
		exists := bf.ReadBool()
		data := bf.ReadBytes(uint(dataLen) - 5)
		if exists {
			if len(data) < 18 {
				s.logger.Warn("Airou entry is too short for a name", zap.Int("data_len", len(data)))
				doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
				return
			}
			name := stringsupport.SJISToUTF8Lossy(bfutil.UpToNull(data[:18]))
			if !s.validateNameInput("partnya", name) {
				doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
				return
			}
		}
		if isNewCat {
			catID, err = s.server.mercenaryRepo.NextAirouID()
			if err != nil {
				s.logger.Error("Failed to get next airou ID", zap.Error(err))
				doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
				return
			}
		}
		if exists {
			catsExist++
			save.WriteUint32(dataLen)
			save.WriteUint32(catID)
			save.WriteBool(exists)
			save.WriteBytes(data)
		}
	}
	save.WriteBytes(bf.DataFromCurrent())
	_, _ = save.Seek(0, 0)
	save.WriteUint8(catsExist)
	comp, err := nullcomp.Compress(save.Data())
	if err != nil {
		s.logger.Error("Failed to compress airou", zap.Error(err))
	} else {
		comp = append([]byte{0x01}, comp...)
		if err := s.server.charRepo.SaveColumn(s.charID, "otomoairou", comp); err != nil {
			s.logger.Error("Failed to save otomoairou", zap.Error(err))
		}
	}
	doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
}

func handleMsgMhfEnumerateAiroulist(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfEnumerateAiroulist)
	resp := byteframe.NewByteFrame()
	airouList := getGuildAirouList(s)
	resp.WriteUint16(uint16(len(airouList)))
	resp.WriteUint16(uint16(len(airouList)))
	for _, cat := range airouList {
		resp.WriteUint32(cat.ID)
		resp.WriteBytes(cat.Name)
		resp.WriteUint32(cat.Experience)
		resp.WriteUint8(cat.Personality)
		resp.WriteUint8(cat.Class)
		resp.WriteUint8(cat.WeaponType)
		resp.WriteUint16(cat.WeaponID)
		resp.WriteUint32(0) // 32 bit unix timestamp, either time at which the cat stops being fatigued or the time at which it started
	}
	doAckBufSucceed(s, pkt.AckHandle, resp.Data())
}

// Airou represents Airou (felyne companion) data.
type Airou struct {
	ID          uint32
	Name        []byte
	Task        uint8
	Personality uint8
	Class       uint8
	Experience  uint32
	WeaponType  uint8
	WeaponID    uint16
}

func getGuildAirouList(s *Session) []Airou {
	var guildCats []Airou
	bannedCats := make(map[uint32]struct{})
	guild, err := s.server.guildRepo.GetByCharID(s.charID)
	if err != nil || guild == nil {
		return guildCats
	}
	usages, err := s.server.mercenaryRepo.GetGuildHuntCatsUsed(s.charID)
	if err != nil {
		s.logger.Warn("Failed to get recently used airous", zap.Error(err))
		return guildCats
	}

	now := TimeAdjusted()
	cooldown := time.Duration(s.server.erupeConfig.GameplayOptions.TreasureHuntPartnyaCooldown) * time.Second
	for _, usage := range usages {
		if now.Before(usage.Start.Add(cooldown)) {
			for _, id := range stringsupport.CSVElems(usage.CatsUsed) {
				bannedCats[uint32(id)] = struct{}{}
			}
		}
	}

	airouData, err := s.server.mercenaryRepo.GetGuildAirou(guild.ID)
	if err != nil {
		s.logger.Warn("Selecting otomoairou based on guild failed", zap.Error(err))
		return guildCats
	}

	for _, data := range airouData {
		if len(data) == 0 {
			continue
		}
		// first byte has cat existence in general, can skip if 0
		if data[0] == 1 {
			decomp, err := nullcomp.DecompressWithLimit(data[1:], maxAirouDecompressedPayload)
			if err != nil {
				s.logger.Warn("decomp failure", zap.Error(err))
				continue
			}
			bf := byteframe.NewByteFrameFromBytes(decomp)
			cats := GetAirouDetails(bf)
			for _, cat := range cats {
				_, exists := bannedCats[cat.ID]
				if cat.Task == 4 && !exists {
					guildCats = append(guildCats, cat)
				}
			}
		}
	}
	return guildCats
}

// GetAirouDetails parses Airou data from a ByteFrame.
func GetAirouDetails(bf *byteframe.ByteFrame) []Airou {
	catCount := bf.ReadUint8()
	cats := make([]Airou, catCount)
	for x := 0; x < int(catCount); x++ {
		var catDef Airou
		// cat sometimes has additional bytes for whatever reason, gift items? timestamp?
		// until actual variance is known we can just seek to end based on start
		catDefLen := bf.ReadUint32()
		catStart, _ := bf.Seek(0, io.SeekCurrent)

		catDef.ID = bf.ReadUint32()
		_, _ = bf.Seek(1, io.SeekCurrent) // unknown value, probably a bool
		catDef.Name = bf.ReadBytes(18)    // always 18 len, reads first null terminated string out of section and discards rest
		catDef.Task = bf.ReadUint8()
		_, _ = bf.Seek(16, io.SeekCurrent) // appearance data and what is seemingly null bytes
		catDef.Personality = bf.ReadUint8()
		catDef.Class = bf.ReadUint8()
		_, _ = bf.Seek(5, io.SeekCurrent)   // affection and colour sliders
		catDef.Experience = bf.ReadUint32() // raw cat rank points, doesn't have a rank
		_, _ = bf.Seek(1, io.SeekCurrent)   // bool for weapon being equipped
		catDef.WeaponType = bf.ReadUint8()  // weapon type, presumably always 6 for melee?
		catDef.WeaponID = bf.ReadUint16()   // weapon id
		_, _ = bf.Seek(catStart+int64(catDefLen), io.SeekStart)
		cats[x] = catDef
	}
	return cats
}
