package channelserver

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"

	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"
	"erupe-ce/server/channelserver/compression/nullcomp"
)

func clearTestSave(full bool) []byte {
	save := make([]byte, zzClearTokenOffset+4)
	binary.LittleEndian.PutUint32(save[zzClearTokenOffset:], zzClearResetToken)
	if full {
		for i := 0; i < 5; i++ {
			slot := save[zzClearNativeOffset+i*4:]
			binary.LittleEndian.PutUint16(slot, uint16(i+1))
			binary.LittleEndian.PutUint16(slot[2:], uint16(i+10))
		}
	}
	return save
}

func TestQuestClearFullCampaign(t *testing.T) {
	save := clearTestSave(true)
	originalSlots := bytes.Clone(save[zzClearNativeOffset:])
	save[zzClearOverflowOffset+5] = 0xa0
	session := &Session{}
	seen := map[uint16]bool{}
	var used [6]byte
	limits := map[byte]int{}
	for _, field := range zzClearFields {
		bits := field.mask << field.shift
		if seen[field.id] || used[field.byteN]&bits != 0 {
			t.Fatalf("overlapping field for %d", field.id)
		}
		seen[field.id] = true
		limits[field.limit]++
		used[field.byteN] |= bits
		for n := byte(1); n <= field.limit; n++ {
			session.updateQuestClearLimits(save)
			if !session.questClearsAvailable(field.id) {
				t.Fatalf("early cap %d at %d", field.id, n)
			}
			next := bytes.Clone(save)
			field.put(next, n)
			if id, err := reconcileQuestClearOverflow(save, next, field.id); err != nil || id != field.id {
				t.Fatalf("clear %d/%d: id=%d err=%v", field.id, n, id, err)
			}
			if id, err := reconcileQuestClearOverflow(next, bytes.Clone(next), field.id); err != nil || id != 0 {
				t.Fatalf("retry %d/%d: id=%d err=%v", field.id, n, id, err)
			}
			save = next
		}
	}
	if len(seen) != 32 || limits[1] != 29 || limits[3] != 1 || limits[7] != 1 || limits[10] != 1 {
		t.Fatal(limits)
	}
	relogged := &Session{}
	relogged.updateQuestClearLimits(save)
	for id := range seen {
		if relogged.questClearsAvailable(id) {
			t.Fatalf("lost cap for %d on reload", id)
		}
	}
	if !relogged.questClearsAvailable(56035) || !bytes.Equal(save[zzClearNativeOffset:], originalSlots) || save[zzClearOverflowOffset+5]&0xf0 != 0xa0 {
		t.Fatal("unrelated quest, original slots or neighboring flags changed")
	}
}

func TestQuestClearStaleAndInvalidSaves(t *testing.T) {
	f := zzClearFields[30] // 56014, 7 clears
	prev := clearTestSave(true)
	f.put(prev, 5)
	stale := clearTestSave(false)
	f.put(stale, 2)
	if id, err := reconcileQuestClearOverflow(prev, stale, 0); err != nil || id != 0 || !bytes.Equal(stale, prev) {
		t.Fatal(id, err)
	}
	for _, tc := range []struct {
		name     string
		value    byte
		admitted uint16
		full     bool
	}{
		{"skipped count", 7, f.id, true}, {"other stage", 6, 53291, true}, {"no stage", 6, 0, true}, {"native still has space", 6, f.id, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := clearTestSave(tc.full)
			f.put(old, 5)
			next := bytes.Clone(old)
			f.put(next, tc.value)
			if _, err := reconcileQuestClearOverflow(old, next, tc.admitted); err == nil {
				t.Fatal("accepted")
			}
		})
	}
	stale = bytes.Clone(prev)
	binary.LittleEndian.PutUint32(stale[zzClearTokenOffset:], 0)
	if _, err := reconcileQuestClearOverflow(prev, stale, 0); err == nil {
		t.Fatal("unrequested reset")
	}
	if _, err := reconcileQuestClearOverflow(prev, prev[:128], 0); err == nil {
		t.Fatal("lost all counters")
	}
	native := clearTestSave(true)
	binary.LittleEndian.PutUint16(native[zzClearNativeOffset:], f.id)
	if _, err := reconcileQuestClearOverflow(native, bytes.Clone(native), 0); err != nil {
		t.Fatal(err)
	}
	if got := f.count(native); got != 10 {
		t.Fatalf("native overshoot=%d", got)
	}
}

func TestQuestClearAdmissionWithoutOptionalCatalogues(t *testing.T) {
	srv := createMockServer()
	srv.erupeConfig.RealClientMode = cfg.ZZ
	stage := NewStage(deliveryDepartureTestStage)
	srv.stages.Store(stage.id, stage)
	s := createMockSession(1, srv)
	if !doStageTransfer(s, 1, stage.id) {
		t.Fatal("pending admission failed")
	}
	setup := &mhfpacket.MsgSysSetStageBinary{StageID: stage.id, BinaryType0: 1, BinaryType1: 3, RawDataPayload: questRunStagePayload(56014, 0)}
	handleMsgSysSetStageBinary(s, setup)
	receipt := s.questDeliveryReceipt.Load()
	if receipt == nil || receipt.questID != 56014 || receipt.admittedAt.IsZero() {
		t.Fatalf("missing late setup: %v", receipt)
	}
	save := clearTestSave(true)
	zzClearFields[30].put(save, 7)
	s.updateQuestClearLimits(save)
	handleMsgSysSetStageBinary(s, setup)
	if s.questDeliveryReceipt.Load() != receipt || s.closed.Load() {
		t.Fatal("repeat setup changed an admitted run")
	}
	newPlayer := createMockSession(2, srv)
	newPlayer.updateQuestClearLimits(save)
	if newPlayer.admitQuestDeliveryLocked(stage, false, time.Now()) {
		t.Fatal("admitted after seven completions")
	}
}

func TestQuestClearSeventhSavedWithReward(t *testing.T) {
	for _, diff := range []bool{false, true} {
		s, repo, _, initial := journalTestSession(t, 1000)
		base := make([]byte, 150820) // ZZ live save length
		copy(base, initial)
		copy(base[zzClearNativeOffset:], clearTestSave(true)[zzClearNativeOffset:])
		f := zzClearFields[30]
		f.put(base, 6)
		repo.loadSaveDataData, _ = nullcomp.Compress(base)
		at := time.Now()
		s.questDeliveryReceipt.Store(&questDeliveryReceipt{questID: 56014, admittedAt: at})
		next := bytes.Clone(base)
		f.put(next, 7)
		packet := &mhfpacket.MsgMhfSavedata{RawDataPayload: next}
		if diff {
			off := zzClearOverflowOffset + int(f.byteN)
			payload := []byte{0, byte((off + 1) >> 8), byte((off + 1) & 255), 2, next[off]}
			packet.SaveType = 1
			packet.RawDataPayload, _ = nullcomp.Compress(payload)
		}
		handleMsgMhfSavedata(s, packet)
		if len(repo.saveAtomicParams) != 1 {
			t.Fatalf("diff=%t: no atomic save", diff)
		}
		p := repo.saveAtomicParams[0]
		raw, err := nullcomp.Decompress(p.CompSave)
		if err != nil || f.count(raw) != 7 || p.questClear == nil || p.questClear.count != 7 || p.questClear.admittedAt != at || s.questClearsAvailable(56014) {
			t.Fatalf("diff=%t: seventh completion or admission evidence missing", diff)
		}
		repo.loadSaveDataData = p.CompSave
		handleMsgMhfSavedata(s, packet)
		if len(repo.saveAtomicParams) != 2 || repo.saveAtomicParams[1].questClear != nil {
			t.Fatalf("diff=%t: retry issued another receipt", diff)
		}
	}
}
