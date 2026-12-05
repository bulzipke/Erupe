package channelserver

import (
	"encoding/binary"
	"fmt"
	"time"

	cfg "erupe-ce/config"
)

// The ZZ save sent to Erupe has a 0x50-byte prefix before the native
// character block. Keep all five retail (quest ID, count) pairs in place.
// The client uses the extension only for a sixth distinct limited quest.
const (
	zzClearOverflowOffset = 0x104
	zzClearNativeOffset   = 0x249ec
	zzClearTokenOffset    = 0x24a00
	zzClearResetToken     = 60
)

// Bit positions are part of the persistent format. Do not derive them from
// sorted DB rows: adding a quest must never shift an existing character's bits.
type questClearField struct {
	id    uint16
	byteN uint8
	shift uint8
	mask  uint8
	limit uint8
}

type questClearReceipt struct {
	questID    uint16
	admittedAt time.Time
	count      uint16
}

var zzClearFields = [...]questClearField{
	{53276, 0, 0, 1, 1}, {55913, 0, 1, 1, 1}, {55914, 0, 2, 1, 1}, {55952, 0, 3, 1, 1},
	{55953, 0, 4, 1, 1}, {55998, 0, 5, 1, 1}, {56041, 0, 6, 1, 1}, {56042, 0, 7, 1, 1},
	{56043, 1, 0, 1, 1}, {56044, 1, 1, 1, 1}, {56045, 1, 2, 1, 1}, {56046, 1, 3, 1, 1},
	{56047, 1, 4, 1, 1}, {56048, 1, 5, 1, 1}, {56049, 1, 6, 1, 1}, {56050, 1, 7, 1, 1},
	{56051, 2, 0, 1, 1}, {56052, 2, 1, 1, 1}, {56053, 2, 2, 1, 1}, {56054, 2, 3, 1, 1},
	{56055, 2, 4, 1, 1}, {56056, 2, 5, 1, 1}, {56058, 2, 6, 1, 1}, {56059, 2, 7, 1, 1},
	{56060, 3, 0, 1, 1}, {56061, 3, 1, 1, 1}, {56062, 3, 2, 1, 1}, {56063, 3, 3, 1, 1},
	{56064, 3, 4, 1, 1}, {55838, 4, 0, 3, 3}, {56014, 4, 2, 7, 7}, {53291, 5, 0, 15, 10},
}

func (f questClearField) overflow(save []byte) byte {
	return save[zzClearOverflowOffset+int(f.byteN)] >> f.shift & f.mask
}

func (f questClearField) put(save []byte, count byte) {
	p := &save[zzClearOverflowOffset+int(f.byteN)]
	*p = *p&^(f.mask<<f.shift) | ((count & f.mask) << f.shift)
}

func (f questClearField) count(save []byte) uint16 {
	count := uint16(f.overflow(save))
	for i := zzClearNativeOffset; i < zzClearTokenOffset; i += 4 {
		if binary.LittleEndian.Uint16(save[i:]) == f.id {
			count = max(count, binary.LittleEndian.Uint16(save[i+2:]))
		}
	}
	return count
}

func (s *Session) updateQuestClearLimits(save []byte) {
	var exhausted uint32
	if len(save) >= zzClearTokenOffset+4 && binary.LittleEndian.Uint32(save[zzClearTokenOffset:]) == zzClearResetToken {
		for i, f := range zzClearFields {
			if f.count(save) >= uint16(f.limit) {
				exhausted |= 1 << i
			}
		}
	}
	s.questClearsExhausted.Store(exhausted)
}

func (s *Session) questClearsAvailable(questID uint16) bool {
	exhausted := s.questClearsExhausted.Load()
	if exhausted != 0 {
		for i, f := range zzClearFields {
			if f.id == questID {
				return exhausted&(1<<i) == 0
			}
		}
	}
	return true
}

func (s *Session) tracksLimitedQuest(id uint16) bool {
	if s.server == nil || s.server.erupeConfig == nil || s.server.erupeConfig.RealClientMode != cfg.ZZ {
		return false
	}
	for _, f := range zzClearFields {
		if f.id == id {
			return true
		}
	}
	return false
}

// Native entries are append-only for the duration of a reset token. Restore
// omitted entries from an older full save without discarding an unrelated ID.
func preserveQuestClearSlots(previous, incoming []byte) error {
	for i := zzClearNativeOffset; i < zzClearTokenOffset; i += 4 {
		id := binary.LittleEndian.Uint16(previous[i:])
		if id == 0 {
			continue
		}
		count := binary.LittleEndian.Uint16(previous[i+2:])
		free := -1
		found := false
		for j := zzClearNativeOffset; j < zzClearTokenOffset; j += 4 {
			next := binary.LittleEndian.Uint16(incoming[j:])
			if next == id {
				if count > binary.LittleEndian.Uint16(incoming[j+2:]) {
					binary.LittleEndian.PutUint16(incoming[j+2:], count)
				}
				found = true
			} else if next == 0 && free < 0 {
				free = j
			}
		}
		if !found {
			if free < 0 {
				return fmt.Errorf("conflicting native clear-counter slots for quest %d", id)
			}
			copy(incoming[free:free+4], previous[i:i+4])
		}
	}
	return nil
}

// This check runs on the reconstructed full save, including delta saves.
// Returning an error rejects the reward and counter together. Re-sending
// an already persisted total does not produce another receipt.
func reconcileQuestClearOverflow(previous, incoming []byte, admitted uint16) (uint16, error) {
	if len(incoming) < zzClearTokenOffset+4 {
		if len(previous) >= zzClearTokenOffset+4 {
			return 0, fmt.Errorf("ZZ save lost its clear-counter block")
		}
		return 0, nil
	}
	var oldToken uint32
	if len(previous) >= zzClearTokenOffset+4 {
		oldToken = binary.LittleEndian.Uint32(previous[zzClearTokenOffset:])
	}
	token := binary.LittleEndian.Uint32(incoming[zzClearTokenOffset:])
	if oldToken == zzClearResetToken && token != zzClearResetToken {
		return 0, fmt.Errorf("unexpected ZZ clear-counter token %d", token)
	}
	if token != zzClearResetToken {
		return 0, nil
	}
	if oldToken == token {
		if err := preserveQuestClearSlots(previous, incoming); err != nil {
			return 0, err
		}
	}
	var increased uint16
	for _, field := range zzClearFields {
		value := field.overflow(incoming)
		var before uint16
		if oldToken == token {
			before = field.count(previous)
			if old := field.overflow(previous); value < old {
				field.put(incoming, old)
				value = old
			}
		}
		if uint16(value) <= before {
			continue
		}
		if field.id != admitted || value > field.limit || uint16(value) != before+1 {
			return 0, fmt.Errorf("invalid clear count for quest %d (%d to %d)", field.id, before, value)
		}
		for i := zzClearNativeOffset; i < zzClearTokenOffset; i += 4 {
			if id := binary.LittleEndian.Uint16(incoming[i:]); id == 0 || id == field.id {
				return 0, fmt.Errorf("quest %d belongs in a native clear-counter slot", field.id)
			}
		}
		increased = field.id
	}
	return increased, nil
}
