package channelserver

import (
	"context"
	"encoding/hex"
	"strings"
	"time"

	"erupe-ce/common/byteframe"
	ps "erupe-ce/common/pascalstring"
	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"

	"go.uber.org/zap"
)

const (
	maxStageIDLength          = 255
	maxHostedStagesPerSession = 32
)

func validStageID(id string) bool {
	return len(id) >= 5 && len(id) <= maxStageIDLength
}

func stageKind(id string) string {
	if len(id) < 5 {
		return ""
	}
	return id[3:5]
}

func hostedStageCount(s *Session) int {
	count := 0
	s.server.stages.Range(func(_ string, stage *Stage) bool {
		stage.RLock()
		hosted := stage.host == s
		stage.RUnlock()
		if hosted {
			count++
		}
		return count < maxHostedStagesPerSession
	})
	return count
}

func handleMsgSysCreateStage(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgSysCreateStage)
	if !validStageID(pkt.StageID) {
		s.logger.Warn("Rejected invalid stage ID", zap.Int("length", len(pkt.StageID)))
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	if hostedStageCount(s) >= maxHostedStagesPerSession {
		s.logger.Warn("Rejected stage creation limit",
			zap.Int("limit", maxHostedStagesPerSession))
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	s.lifecycleMu.Lock()
	lifecycleHeld := true
	defer func() {
		if lifecycleHeld {
			s.lifecycleMu.Unlock()
		}
	}()
	if s.closed.Load() {
		s.lifecycleMu.Unlock()
		lifecycleHeld = false
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	stage := NewStage(pkt.StageID)
	stage.host = s
	stage.maxPlayers = uint16(pkt.PlayerCount)
	created := s.server.stages.StoreIfAbsent(pkt.StageID, stage)
	s.lifecycleMu.Unlock()
	lifecycleHeld = false
	if created {
		doAckSimpleSucceed(s, pkt.AckHandle, []byte{0x00, 0x00, 0x00, 0x00})
	} else {
		doAckSimpleFail(s, pkt.AckHandle, []byte{0x00, 0x00, 0x00, 0x00})
	}
}

func handleMsgSysStageDestruct(s *Session, p mhfpacket.MHFPacket) {} // stub: unimplemented

func doStageTransfer(s *Session, ackHandle uint32, stageID string) bool {
	admittedAt := TimeAdjusted()
	var pallonePlan *palloneDeparturePlan
	if stageKind(stageID) == "Qs" {
		pallonePlan = s.server.preparePalloneDeparture(admittedAt)
	}
	var towerEvent TowerEvent
	if stageKind(stageID) == "Qs" && s.server.erupeConfig.TowerRotation.Enabled {
		var err error
		towerEvent, err = s.server.towerEvent(admittedAt)
		if err != nil {
			doAckSimpleFail(s, ackHandle, make([]byte, 4))
			return false
		}
	}
	if !validStageID(stageID) {
		s.logger.Warn("Rejected invalid stage transfer ID", zap.Int("length", len(stageID)))
		doAckSimpleFail(s, ackHandle, make([]byte, 4))
		return false
	}
	if _, exists := s.server.stages.Get(stageID); !exists &&
		hostedStageCount(s) >= maxHostedStagesPerSession {
		s.logger.Warn("Rejected stage transfer creation limit",
			zap.Int("limit", maxHostedStagesPerSession))
		doAckSimpleFail(s, ackHandle, make([]byte, 4))
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	preparedAccess, accessErr := s.prepareQuestAccessAdmission(ctx, stageID)
	var preparedReturn *returnQuestEligibilitySnapshot
	var returnErr error
	if accessErr == nil {
		preparedReturn, returnErr = s.prepareReturnQuestAdmission(ctx, stageID)
	}
	cancel()
	if returnErr != nil && s.logger != nil {
		s.logger.Warn("Return quest expiry evidence unavailable before stage admission", zap.Error(returnErr))
	}
	if accessErr != nil {
		s.logger.Warn("Quest authority unavailable before stage admission", zap.Error(accessErr))
		doAckSimpleFail(s, ackHandle, make([]byte, 4))
		return false
	}
	s.lifecycleMu.Lock()
	lifecycleHeld := true
	defer func() {
		if lifecycleHeld {
			s.lifecycleMu.Unlock()
		}
	}()
	if s.closed.Load() {
		s.lifecycleMu.Unlock()
		lifecycleHeld = false
		doAckSimpleFail(s, ackHandle, make([]byte, 4))
		return false
	}
	var stage *Stage
	var created bool
	mezFesRoom := s.server.worldType == 6 && isMezFesMatchRoom(stageID)
	for {
		if mezFesRoom {
			// A matching room must have been created by its host. A guest
			// acting on an expired result must not recreate that room.
			var exists bool
			stage, exists = s.server.stages.Get(stageID)
			if !exists {
				s.lifecycleMu.Unlock()
				lifecycleHeld = false
				doAckSimpleFail(s, ackHandle, make([]byte, 4))
				return false
			}
		} else {
			stage, created = s.server.stages.GetOrCreate(stageID)
		}
		stage.Lock()
		// Empty-stage cleanup removes the map entry while holding this same
		// stage lock. If it won the race after our lookup, retry against the
		// current map entry instead of joining an orphaned stage.
		if s.server.stages.IsCurrent(stageID, stage) {
			break
		}
		stage.Unlock()
	}
	if created {
		stage.host = s
	}
	_, alreadyClient := stage.clients[s]
	_, hasReservation := stage.reservedClientSlots[s.charID]
	if !alreadyClient && stageKind(stageID) == "Qs" && s.server.erupeConfig.TowerRotation.Enabled {
		setup := stage.rawBinaryData[stageBinaryKey{1, 3}]
		qid, _, _, decoded := decodeQuestRunSetupFromStageBinary(stageID, 1, 3, setup)
		if decoded && towerSetupIsTower(qid, setup) && !towerEvent.Active(admittedAt) {
			stage.Unlock()
			doAckSimpleFail(s, ackHandle, make([]byte, 4))
			return false
		}
	}
	matchClosed := mezFesRoom && (stage.locked || stage.password != "" || (len(stage.clients) == 0 && stage.host != s))
	noFreeSlot := !hasReservation && len(stage.clients)+len(stage.reservedClientSlots) >= int(stage.maxPlayers)
	if !alreadyClient && (matchClosed || noFreeSlot) {
		stage.Unlock()
		if created {
			s.server.stages.CompareAndDelete(stageID, stage)
		}
		s.lifecycleMu.Unlock()
		lifecycleHeld = false
		doAckSimpleFail(s, ackHandle, []byte{0x00, 0x00, 0x00, 0x01})
		return false
	}
	if !s.admitQuestDeliveryWithReturnLocked(stage, alreadyClient, time.Now(), preparedReturn, preparedAccess) {
		stage.Unlock()
		if created {
			s.server.stages.CompareAndDelete(stageID, stage)
		}
		s.lifecycleMu.Unlock()
		lifecycleHeld = false
		doAckSimpleFail(s, ackHandle, make([]byte, 4))
		return false
	}
	if stageKind(stageID) == "Qs" && !alreadyClient && len(stage.clients) == 0 {
		// A reused stage name represents a fresh run after its last hunter left.
		stage.towerGuardianRunID = newTowerGuardianRunID()
	}
	stage.clients[s] = s.charID
	delete(stage.reservedClientSlots, s.charID)
	if mezFesRoom {
		// The group room has been used. Let the last player to leave retire it immediately.
		stage.emptyGraceUntil = time.Time{}
	}
	updateQuestPartyTrackingLocked(stage, s, alreadyClient)
	stage.Unlock()

	// Ensure this session no longer belongs to reservations.
	s.Lock()
	oldStage := s.stage
	s.Unlock()
	if oldStage != nil && oldStage != stage {
		removeSessionFromStage(s)
	}

	// Save our new stage pointer.
	s.Lock()
	if s.stage != stage {
		s.mercenaryConsent = mercenaryConsent{}
	}
	s.stage = stage
	s.Unlock()
	var ravienteQuestID uint16
	var weaponQuestID uint16
	var weaponGeneration uint64
	recordWeaponDeparture := false
	if stageKind(stageID) == "Qs" {
		if !alreadyClient {
			s.beginMercenaryDeparture(stage, admittedAt)
			s.towerGuardianRunID = ""
			s.palloneDeparture = pallonePlan
			s.palloneDepartureStarted = admittedAt
			s.towerGuardianQuestID = 0
			// A fresh quest entry must not inherit the result snapshot of an
			// abandoned earlier attempt. A validated setup below repopulates it.
			s.clearQuestConquestLevel(0)
		}
		// Guests do not necessarily send SET_STAGE_BINARY themselves.  Decode
		// the host's stored quest setup when they actually enter the quest so
		// Raviente participation reflects real combat/support-stage entry.
		stage.RLock()
		questSetup := append([]byte(nil), stage.rawBinaryData[stageBinaryKey{1, 3}]...)
		stage.RUnlock()
		questID, runMode, conquestLevel, decoded := decodeQuestRunSetupFromStageBinary(stageID, 1, 3, questSetup)
		if decoded && !alreadyClient {
			s.capturePalloneStageLocked(questID, stageID, admittedAt, pallonePlan, true)
		}
		if decoded {
			// Weapon usage is independent of client mode. Keeping the decoded ID
			// lets a later ZZ result attach the departure weapon to its exact run.
			weaponQuestID = questID
			if !alreadyClient {
				s.towerGuardianRunID = stage.towerGuardianRunID
				s.towerGuardianQuestID = questID
			}
		}
		if s.server.erupeConfig.RealClientMode == cfg.ZZ && decoded {
			s.storeQuestRunMode(questID, runMode)
			s.storeQuestConquestLevel(questID, conquestLevel)
			ravienteQuestID = questID
		}
		s.beginQuestRun()
		if !alreadyClient {
			// A new first entry supersedes any result snapshot or pending stage
			// from an older attempt. Only a validated quest setup is countable;
			// if it is still in flight, SET_STAGE_BINARY completes the work.
			s.questWeaponState.Store(0)
			s.questWeaponGeneration++
			weaponGeneration = s.questWeaponGeneration
			s.towerDepartureEvent = towerEvent
			s.towerDepartureStarted = admittedAt
			s.towerDepartureGeneration = 0
			s.towerMissionDayStart = time.Time{}
			if decoded && towerSetupIsTower(questID, questSetup) {
				s.pinTowerDeparture(towerEvent, admittedAt)
			}
			s.divaTacticsRun = divaInterceptionRun{Generation: weaponGeneration, StartedAt: TimeAdjusted()}
			s.divaBattleRun = divaBattleSongRun{Generation: weaponGeneration, StartedAt: TimeAdjusted()}
			if s.server.erupeConfig.RealClientMode != cfg.ZZ {
				// Older modes do not have a validated setup decoder. Leave them
				// uncounted rather than allowing arbitrary Qs stage names to inflate
				// the public usage rankings.
				s.questWeaponPendingStage = ""
				s.questWeaponPendingGeneration = 0
			} else if decoded {
				s.questWeaponPendingStage = ""
				s.questWeaponPendingGeneration = 0
				recordWeaponDeparture = true
			} else {
				s.questWeaponPendingStage = stageID
				s.questWeaponPendingGeneration = weaponGeneration
			}
		}
	} else {
		// Failed or abandoned quests may not send a record log. Returning to any
		// non-quest stage is therefore the reliable boundary for stale run state.
		s.clearQuestRunMode(0)
		s.endQuestRun()
		s.questWeaponPendingStage = ""
		s.questWeaponPendingGeneration = 0
	}
	s.lifecycleMu.Unlock()
	lifecycleHeld = false
	if ravienteQuestID != 0 {
		s.server.recordRavienteQuestParticipant(ravienteQuestID, s)
	}

	// Tell the client to cleanup its current stage objects.
	// Use blocking send to ensure this critical cleanup packet is not dropped.
	s.QueueSendMHF(&mhfpacket.MsgSysCleanupObject{})

	// Confirm the stage entry.
	doAckSimpleSucceed(s, ackHandle, []byte{0x00, 0x00, 0x00, 0x00})

	newNotif := byteframe.NewByteFrame()

	// Cast existing user data to new user
	if !s.server.usesChannelPresence() && !s.loaded {
		s.loaded = true

		// Lock server to safely iterate over sessions map
		// We need to copy the session list first to avoid holding the lock during packet building
		s.server.Lock()
		var sessionList []*Session
		for _, session := range s.server.sessions {
			if s == session || !session.loaded {
				continue
			}
			sessionList = append(sessionList, session)
		}
		s.server.Unlock()

		// Build packets for each session without holding the lock
		var temp mhfpacket.MHFPacket
		for _, session := range sessionList {
			temp = &mhfpacket.MsgSysInsertUser{CharID: session.charID}
			newNotif.WriteUint16(uint16(temp.Opcode()))
			_ = temp.Build(newNotif, s.clientContext)
			for i := 0; i < 3; i++ {
				temp = &mhfpacket.MsgSysNotifyUserBinary{
					CharID:     session.charID,
					BinaryType: uint8(i + 1),
				}
				newNotif.WriteUint16(uint16(temp.Opcode()))
				_ = temp.Build(newNotif, s.clientContext)
			}
		}
	}

	if s.stage != nil { // avoids lock up when using bed for dream quests
		// Notify the client to duplicate the existing objects.
		s.logger.Info("Sending existing stage objects", zap.String("session", s.Name))

		// Lock stage to safely iterate over objects map
		// We need to copy the objects list first to avoid holding the lock during packet building
		s.stage.RLock()
		var objectList []*Object
		for _, obj := range s.stage.objects {
			if obj.ownerCharID == s.charID {
				continue
			}
			objectList = append(objectList, obj)
		}
		s.stage.RUnlock()

		// Build packets for each object without holding the lock
		var temp mhfpacket.MHFPacket
		for _, obj := range objectList {
			temp = &mhfpacket.MsgSysDuplicateObject{
				ObjID:       obj.id,
				X:           obj.x,
				Y:           obj.y,
				Z:           obj.z,
				Unk0:        0,
				OwnerCharID: obj.ownerCharID,
			}
			newNotif.WriteUint16(uint16(temp.Opcode()))
			_ = temp.Build(newNotif, s.clientContext)
		}
	}

	// FIX: Always send stage transfer packet, even if empty.
	// The client expects this packet to complete the zone change, regardless of content.
	// Previously, if newNotif was empty (no users, no objects), no packet was sent,
	// causing the client to timeout after 60 seconds.
	if s.server.usesChannelPresence() {
		s.sendStagePresence(newNotif.Data())
	} else {
		s.QueueSend(newNotif.Data())
	}
	s.startDailyCoins()
	s.startCafeBonus()
	s.startDashboardCoinNotices()
	if !s.mezChatReady {
		s.mezChatReady = true
		s.sendMezLoginNotice()
	}
	// Queue every transition packet before the database write, so statistics
	// cannot hold up the client's stage transition.
	if recordWeaponDeparture {
		s.observePalloneStage("quest_stage_join_accepted", weaponQuestID, stageID)
		s.captureDivaBattleSongDeparture(weaponQuestID, weaponGeneration)
		s.captureDivaInterceptionDeparture(weaponQuestID, weaponGeneration)
		s.recordQuestWeaponDeparture(weaponQuestID, weaponGeneration)
	}
	return true
}

// updateQuestPartyTrackingLocked marks every participant once a quest stage
// has held more than one client. The flag remains set even if a party member
// leaves early, so the result cannot later be mistaken for a solo hunt.
// stage must be write-locked by the caller.
func updateQuestPartyTrackingLocked(stage *Stage, joining *Session, alreadyClient bool) {
	if stageKind(stage.id) != "Qs" {
		return
	}
	if !alreadyClient {
		joining.questHadParty.Store(false)
	}
	if len(stage.clients) <= 1 {
		return
	}
	for session := range stage.clients {
		session.questHadParty.Store(true)
	}
}

// stageEmptyGrace: a transient stage stays out of the empty-stage sweep this long after its creation.
// A quest departure is MSG_SYS_CREATE_STAGE, then MSG_SYS_RESERVE_STAGE about 300 ms later; in between the
// stage has neither clients nor reservations, and any other session's cleanup swept it (observed
// 2026-09-30: "Destructed stage sl2Qs200p0a2u0" 54 ms after its creation, then the host's reservation
// failed with "Failed to get stage" and the client showed a communication error). Stages the host
// abandons are still swept by later cleanups and by destructEmptyHostedStages on its disconnect.
var stageEmptyGrace = 30 * time.Second

func destructEmptyStages(s *Session) {
	now := time.Now()
	s.server.stages.Range(func(id string, stage *Stage) bool {
		kind := stageKind(id)
		stage.Lock()
		transient := kind == "Qs" || kind == "Ms" || kind == "Gs" || kind == "Ls"
		isEmpty := len(stage.reservedClientSlots) == 0 && len(stage.clients) == 0
		protected := now.Before(stage.emptyGraceUntil)
		deleted := isEmpty && transient && !protected && s.server.stages.CompareAndDelete(id, stage)
		stage.Unlock()

		if deleted {
			s.logger.Debug("Destructed stage", zap.String("stage.id", id))
		}
		return true
	})
}

func destructEmptyHostedStages(s *Session) {
	s.server.stages.Range(func(id string, stage *Stage) bool {
		stage.Lock()
		emptyHostedStage := stage.host == s &&
			len(stage.reservedClientSlots) == 0 &&
			len(stage.clients) == 0
		deleted := emptyHostedStage && s.server.stages.CompareAndDelete(id, stage)
		stage.Unlock()
		if deleted {
			s.logger.Debug("Destructed hosted stage", zap.String("stage.id", id))
		}
		return true
	})
}

func removeSessionFromStage(s *Session) {
	s.Lock()
	stage := s.stage
	s.Unlock()
	if stage == nil {
		return
	}

	// Acquire stage lock to protect concurrent access to clients and objects maps
	// This prevents race conditions when multiple goroutines access these maps
	stage.Lock()

	// Remove client from old stage.
	delete(stage.clients, s)

	// Delete old stage objects owned by the client.
	// We must copy the objects to delete to avoid modifying the map while iterating
	var objectsToDelete []*Object
	replacementInStage := false
	for session, charID := range stage.clients {
		if session != s && charID == s.charID {
			replacementInStage = true
			break
		}
	}
	if !replacementInStage {
		for _, object := range stage.objects {
			if object.ownerCharID == s.charID {
				objectsToDelete = append(objectsToDelete, object)
			}
		}
	}

	// Delete from map while still holding lock
	for _, object := range objectsToDelete {
		delete(stage.objects, object.ownerCharID)
	}

	// CRITICAL FIX: Unlock BEFORE broadcasting to avoid deadlock
	// BroadcastMHF also tries to lock the stage, so we must release our lock first
	stage.Unlock()

	// Now broadcast the deletions (without holding the lock)
	for _, object := range objectsToDelete {
		stage.BroadcastMHF(&mhfpacket.MsgSysDeleteObject{ObjID: object.id}, s)
	}

	destructEmptyStages(s)
	destructEmptyHostedStages(s)
	destructEmptySemaphores(s)
}

func isStageFull(s *Session, StageID string) bool {
	stage, exists := s.server.stages.Get(StageID)

	if exists {
		// Lock stage to safely check client counts
		// Read the values we need while holding RLock, then release immediately
		// to avoid deadlock with other functions that might hold server lock
		stage.RLock()
		reserved := len(stage.reservedClientSlots)
		clients := len(stage.clients)
		_, hasReservation := stage.reservedClientSlots[s.charID]
		maxPlayers := stage.maxPlayers
		stage.RUnlock()

		if hasReservation {
			return false
		}
		return reserved+clients >= int(maxPlayers)
	}
	return false
}

func handleMsgSysEnterStage(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgSysEnterStage)

	if isStageFull(s, pkt.StageID) {
		doAckSimpleFail(s, pkt.AckHandle, []byte{0x00, 0x00, 0x00, 0x01})
		return
	}

	s.Lock()
	oldStage := s.stage
	s.Unlock()

	// Reserve the old stage before transferring so transient stages cannot be
	// destroyed between leaving and a later back-stage request.
	if oldStage != nil {
		oldStage.Lock()
		oldStage.reservedClientSlots[s.charID] = false
		oldStage.Unlock()
		s.stageMoveStack.Push(oldStage.id)
	}

	if !doStageTransfer(s, pkt.AckHandle, pkt.StageID) {
		if oldStage != nil {
			oldStage.Lock()
			delete(oldStage.reservedClientSlots, s.charID)
			oldStage.Unlock()
			_, _ = s.stageMoveStack.Pop()
		}
		return
	}

	s.Lock()
	if s.reservationStage != nil {
		s.reservationStage = nil
	}
	s.Unlock()
}

func handleMsgSysBackStage(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgSysBackStage)

	// Transfer back to the saved stage ID before the previous move or enter.
	backStage, err := s.stageMoveStack.Pop()
	if backStage == "" || err != nil {
		backStage = "sl1Ns200p0a0u0"
	}

	if isStageFull(s, backStage) {
		s.stageMoveStack.Push(backStage)
		doAckSimpleFail(s, pkt.AckHandle, []byte{0x00, 0x00, 0x00, 0x01})
		return
	}

	s.Lock()
	oldStage := s.stage
	s.Unlock()
	if !doStageTransfer(s, pkt.AckHandle, backStage) {
		s.stageMoveStack.Push(backStage)
		return
	}

	if oldStage != nil {
		oldStage.Lock()
		delete(oldStage.reservedClientSlots, s.charID)
		oldStage.Unlock()
		destructEmptyStages(s)
	}
}

func handleMsgSysMoveStage(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgSysMoveStage)

	if isStageFull(s, pkt.StageID) {
		doAckSimpleFail(s, pkt.AckHandle, []byte{0x00, 0x00, 0x00, 0x01})
		return
	}

	doStageTransfer(s, pkt.AckHandle, pkt.StageID)
}

func handleMsgSysLeaveStage(s *Session, p mhfpacket.MHFPacket) {} // stub: unimplemented

func handleMsgSysLockStage(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgSysLockStage)
	stage, exists := s.server.stages.Get(pkt.StageID)
	if exists {
		stage.Lock()
		stage.locked = true
		stage.Unlock()
	}
	doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
}

func handleMsgSysUnlockStage(s *Session, p mhfpacket.MHFPacket) {
	s.Lock()
	reservationStage := s.reservationStage
	s.Unlock()
	if reservationStage != nil {
		reservationStage.Lock()
		charIDs := make([]uint32, 0, len(reservationStage.reservedClientSlots))
		for charID := range reservationStage.reservedClientSlots {
			charIDs = append(charIDs, charID)
			delete(reservationStage.reservedClientSlots, charID)
		}
		if len(reservationStage.clients) == 0 {
			s.server.stages.CompareAndDelete(reservationStage.id, reservationStage)
		}
		reservationStage.Unlock()

		s.Lock()
		if s.reservationStage == reservationStage {
			s.reservationStage = nil
		}
		s.Unlock()

		for _, charID := range charIDs {
			session := s.server.FindSessionByCharID(charID)
			if session != nil {
				session.Lock()
				if session.reservationStage == reservationStage {
					session.reservationStage = nil
				}
				session.Unlock()
				session.QueueSendMHFNonBlocking(&mhfpacket.MsgSysStageDestruct{})
			}
		}
	}

	// Recruitment selection can be cancelled after CREATE_STAGE but before
	// RESERVE_STAGE. Explicit cancellation must remove our empty hosted stages
	// immediately, even while the general empty-stage sweep's grace is active.
	destructEmptyHostedStages(s)
	destructEmptyStages(s)
}

func handleMsgSysReserveStage(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgSysReserveStage)
	s.lifecycleMu.Lock()
	lifecycleHeld := true
	defer func() {
		if lifecycleHeld {
			s.lifecycleMu.Unlock()
		}
	}()
	if s.closed.Load() {
		s.lifecycleMu.Unlock()
		lifecycleHeld = false
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	stage, exists := s.server.stages.Get(pkt.StageID)
	if !exists {
		s.lifecycleMu.Unlock()
		lifecycleHeld = false
		s.logger.Error("Failed to get stage", zap.String("StageID", pkt.StageID))
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}

	s.Lock()
	stagePass := s.stagePass
	s.Unlock()

	success := false
	newReservation := false
	stage.Lock()
	// Empty-stage cleanup can remove the map entry after Get but before this
	// lock is acquired. Never attach a reservation to that orphaned stage.
	if !s.server.stages.IsCurrent(pkt.StageID, stage) {
		stage.Unlock()
		s.lifecycleMu.Unlock()
		lifecycleHeld = false
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	if _, alreadyReserved := stage.reservedClientSlots[s.charID]; alreadyReserved {
		switch pkt.Ready {
		case 1: // 0x01
			stage.reservedClientSlots[s.charID] = false
		case 17: // 0x11
			stage.reservedClientSlots[s.charID] = true
		}
		success = true
	} else if uint16(len(stage.reservedClientSlots)) < stage.maxPlayers &&
		!stage.locked &&
		(len(stage.password) == 0 || stage.password == stagePass) {
		stage.reservedClientSlots[s.charID] = false
		success = true
		newReservation = true
	}
	stage.Unlock()

	if newReservation {
		// Save the reservation stage in the session for later use in
		// MsgSysUnreserveStage.
		s.Lock()
		s.reservationStage = stage
		s.Unlock()
	}
	s.lifecycleMu.Unlock()
	lifecycleHeld = false
	if success {
		doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
	} else {
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
	}
}

func handleMsgSysUnreserveStage(s *Session, p mhfpacket.MHFPacket) {
	s.Lock()
	stage := s.reservationStage
	s.reservationStage = nil
	s.Unlock()
	if stage != nil {
		stage.Lock()
		delete(stage.reservedClientSlots, s.charID)
		stage.Unlock()
	}
}

func handleMsgSysSetStagePass(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgSysSetStagePass)
	s.Lock()
	stage := s.reservationStage
	s.Unlock()
	if stage != nil {
		stage.Lock()
		// Will only exist if host.
		if _, exists := stage.reservedClientSlots[s.charID]; exists {
			stage.password = pkt.Password
		}
		stage.Unlock()
	} else {
		// Store for use on next ReserveStage.
		s.Lock()
		s.stagePass = pkt.Password
		s.Unlock()
	}
}

func handleMsgSysSetStageBinary(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgSysSetStageBinary)
	if pkt.BinaryType0 == 254 && pkt.BinaryType1 == 32 {
		s.recordLegendQuestRoster(pkt)
		return
	}
	questID, runMode, conquestLevel, questSetupDecoded := decodeQuestRunSetupFromStageBinary(
		pkt.StageID,
		pkt.BinaryType0,
		pkt.BinaryType1,
		pkt.RawDataPayload,
	)
	runModeDecoded := questSetupDecoded && s.server.erupeConfig.RealClientMode == cfg.ZZ
	if s.server.erupeConfig.DebugOptions.QuestTools {
		fields := []zap.Field{
			zap.Uint32("charID", uint32(s.charID)),
			zap.String("name", s.Name),
			zap.String("stageID", pkt.StageID),
			zap.Uint8("binaryType0", pkt.BinaryType0),
			zap.Uint8("binaryType1", pkt.BinaryType1),
			zap.Int("payloadBytes", len(pkt.RawDataPayload)),
			zap.String("payloadHex", hex.EncodeToString(pkt.RawDataPayload)),
		}
		if runModeDecoded {
			fields = append(fields,
				zap.Uint16("questID", questID),
				zap.String("runMode", runMode.String()),
				zap.Uint16("conquestLevel", conquestLevel),
			)
		}
		s.logger.Debug("QuestStageBinaryDiagnostic", fields...)
	}
	stage, exists := s.server.stages.Get(pkt.StageID)
	if exists {
		const maxStageBinaryEntries = 256
		key := stageBinaryKey{pkt.BinaryType0, pkt.BinaryType1}
		var questClients []*Session
		var deliveryRejected []questDeliveryDepartureRejection
		stage.Lock()
		_, replacing := stage.rawBinaryData[key]
		stored := replacing || len(stage.rawBinaryData) < maxStageBinaryEntries
		if stored {
			var allowed bool
			allowed, deliveryRejected = s.validateQuestDeliverySetupLocked(stage, pkt, questID, questSetupDecoded)
			if !allowed {
				stage.Unlock()
				rejectQuestDeliveryDepartures(stage, deliveryRejected)
				return
			}
			stage.rawBinaryData[key] = append([]byte(nil), pkt.RawDataPayload...)
			if questSetupDecoded && stageKind(pkt.StageID) == "Qs" {
				questClients = make([]*Session, 0, len(stage.clients))
				for session := range stage.clients {
					questClients = append(questClients, session)
				}
			}
		}
		stage.Unlock()
		if stored && stageKind(pkt.StageID) == "Qs" {
			s.observeMercenaryDeparture(stage, pkt)
		}
		rejectQuestDeliveryDepartures(stage, deliveryRejected)
		if stored && questSetupDecoded {
			s.observePalloneStage("stage_setup_accepted", questID, pkt.StageID)
		}
		if runModeDecoded && !s.closed.Load() {
			s.storeQuestRunMode(questID, runMode)
			s.storeQuestConquestLevel(questID, conquestLevel)
		}
		type pendingWeaponDeparture struct {
			session    *Session
			generation uint64
		}
		pendingWeaponDepartures := make([]pendingWeaponDeparture, 0, len(questClients))
		// Arm every participant before any repository call. A slow query for the
		// first hunter must not leave the remaining hunters' departures exposed
		// to a concurrent town transfer or result packet.
		for _, session := range questClients {
			session.lifecycleMu.Lock()
			session.Lock()
			palloneStillHere := session.stage == stage
			session.Unlock()
			if palloneStillHere {
				session.capturePalloneStageLocked(questID, pkt.StageID, TimeAdjusted(), session.palloneDeparture, false)
			}
			if session.questWeaponPendingStage == pkt.StageID &&
				towerSetupIsTower(questID, pkt.RawDataPayload) {
				session.pinTowerDeparture(session.towerDepartureEvent, session.towerDepartureStarted)
			}
			if session.towerGuardianRunID == "" && session.questWeaponGeneration != 0 {
				session.towerGuardianRunID = stage.towerGuardianRunID
				session.towerGuardianQuestID = questID
			}
			session.lifecycleMu.Unlock()
			if generation, pending := session.armPendingQuestWeaponDeparture(pkt.StageID, questID); pending {
				pendingWeaponDepartures = append(pendingWeaponDepartures, pendingWeaponDeparture{
					session: session, generation: generation,
				})
			}
		}
		for _, session := range questClients {
			if runModeDecoded {
				session.storeQuestConquestLevel(questID, conquestLevel)
				s.server.recordRavienteQuestParticipant(questID, session)
			}
		}
		for _, departure := range pendingWeaponDepartures {
			departure.session.captureDivaBattleSongDeparture(questID, departure.generation)
			departure.session.captureDivaInterceptionDeparture(questID, departure.generation)
			departure.session.recordArmedQuestWeaponDeparture(questID, departure.generation)
		}
		if !stored {
			s.logger.Warn("Stage binary entry limit reached", zap.String("StageID", pkt.StageID))
		}
	} else {
		s.logger.Warn("Failed to get stage", zap.String("StageID", pkt.StageID))
	}
}

func handleMsgSysGetStageBinary(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgSysGetStageBinary)
	stage, exists := s.server.stages.Get(pkt.StageID)
	if exists {
		stage.RLock()
		binaryData, gotBinary := stage.rawBinaryData[stageBinaryKey{pkt.BinaryType0, pkt.BinaryType1}]
		binaryData = append([]byte(nil), binaryData...)
		stage.RUnlock()
		if gotBinary {
			doAckBufSucceed(s, pkt.AckHandle, binaryData)
		} else if pkt.BinaryType1 == 4 {
			// Server-generated binary used for guild room checks and lobby state.
			// Earlier clients (G1) crash on a completely empty response when parsing
			// this during lobby initialization, so return a minimal valid structure
			// with a zero entry count.
			doAckBufSucceed(s, pkt.AckHandle, make([]byte, 4))
		} else {
			s.logger.Warn("Failed to get stage binary", zap.Uint8("BinaryType0", pkt.BinaryType0), zap.Uint8("pkt.BinaryType1", pkt.BinaryType1))
			doAckBufSucceed(s, pkt.AckHandle, make([]byte, 4))
		}
	} else {
		s.logger.Warn("Failed to get stage", zap.String("StageID", pkt.StageID))
		doAckBufSucceed(s, pkt.AckHandle, make([]byte, 4))
	}
	s.logger.Debug("MsgSysGetStageBinary Done!")
}

func handleMsgSysWaitStageBinary(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgSysWaitStageBinary)
	stage, exists := s.server.stages.Get(pkt.StageID)
	if exists {
		if pkt.BinaryType0 == 1 && pkt.BinaryType1 == 12 {
			// This might contain the hunter count, or max player count?
			doAckBufSucceed(s, pkt.AckHandle, []byte{0x04, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00})
			return
		}
		for i := 0; i < 10; i++ {
			s.logger.Debug("MsgSysWaitStageBinary before lock and get stage")
			stage.Lock()
			stageBinary, gotBinary := stage.rawBinaryData[stageBinaryKey{pkt.BinaryType0, pkt.BinaryType1}]
			stage.Unlock()
			s.logger.Debug("MsgSysWaitStageBinary after lock and get stage")
			if gotBinary {
				doAckBufSucceed(s, pkt.AckHandle, stageBinary)
				return
			} else {
				s.logger.Debug("Waiting stage binary", zap.Uint8("BinaryType0", pkt.BinaryType0), zap.Uint8("pkt.BinaryType1", pkt.BinaryType1))
				time.Sleep(1 * time.Second)
				continue
			}
		}
		s.logger.Warn("MsgSysWaitStageBinary stage binary timeout")
		doAckBufSucceed(s, pkt.AckHandle, []byte{})
	} else {
		s.logger.Warn("Failed to get stage", zap.String("StageID", pkt.StageID))
		doAckBufSucceed(s, pkt.AckHandle, make([]byte, 4))
	}
	s.logger.Debug("MsgSysWaitStageBinary Done!")
}

func handleMsgSysEnumerateStage(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgSysEnumerateStage)

	// Build the response
	bf := byteframe.NewByteFrame()
	var joinable uint16
	bf.WriteUint16(0)
	s.server.stages.Range(func(sid string, stage *Stage) bool {
		stage.RLock()

		if len(stage.reservedClientSlots) == 0 && len(stage.clients) == 0 {
			stage.RUnlock()
			return true
		}
		if !strings.Contains(stage.id, pkt.StagePrefix) {
			stage.RUnlock()
			return true
		}
		joinable++

		bf.WriteUint16(uint16(len(stage.reservedClientSlots)))
		bf.WriteUint16(uint16(len(stage.clients)))
		if strings.HasPrefix(stage.id, "sl2Ls") {
			bf.WriteUint16(uint16(len(stage.clients) + len(stage.reservedClientSlots)))
		} else {
			bf.WriteUint16(uint16(len(stage.clients)))
		}
		bf.WriteUint16(stage.maxPlayers)
		var flags uint8
		if stage.locked {
			flags |= 1
		}
		if len(stage.password) > 0 {
			flags |= 2
		}
		bf.WriteUint8(flags)
		ps.Uint8(bf, sid, false)
		stage.RUnlock()
		return true
	})
	_, _ = bf.Seek(0, 0)
	bf.WriteUint16(joinable)

	doAckBufSucceed(s, pkt.AckHandle, bf.Data())
}
