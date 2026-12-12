package channelserver

import (
	"encoding/binary"
	"fmt"

	"erupe-ce/common/bfutil"
	"erupe-ce/common/byteframe"
	"erupe-ce/common/stringsupport"
	"erupe-ce/network/mhfpacket"

	"go.uber.org/zap"
)

// writeGoocooList is shared by ENUMERATE_GUACOT and LOAD_HOUSE (garden).
// ZZ reuses a zero-state record, otherwise it assigns the list length as the
// next ID. Omitting a hole in [empty,1,2,3,4] would allocate ID 4 twice.
func writeGoocooList(s *Session, cid uint32, bf *byteframe.ByteFrame) error {
	slots, err := s.server.goocooRepo.LoadSlots(cid)
	if err != nil {
		return err
	}
	count := len(slots)
	for count > 0 && slots[count-1] == nil {
		count--
	}
	bf.WriteUint16(uint16(count))
	bf.WriteUint16(0)
	for i, data := range slots[:count] {
		if data == nil {
			empty := mhfpacket.Goocoo{Index: uint32(i), Name: []byte{0}}
			empty.WriteEntry(bf)
			continue
		}
		// A damaged record would shift all following IDs or reuse another slot.
		const header = mhfpacket.GoocooEntryHeaderSize
		if len(data) < header || len(data) != header+int(data[header-1]) || binary.BigEndian.Uint32(data) != uint32(i) {
			return fmt.Errorf("invalid stored goocoo record in slot %d", i)
		}
		bf.WriteBytes(data)
	}
	return nil
}

func handleMsgMhfEnumerateGuacot(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfEnumerateGuacot)
	bf := byteframe.NewByteFrame()
	if err := writeGoocooList(s, s.charID, bf); err != nil {
		s.logger.Error("Failed to load goocoo slots", zap.Uint32("charID", s.charID), zap.Error(err))
		doAckBufFail(s, pkt.AckHandle, nil)
		return
	}
	doAckBufSucceed(s, pkt.AckHandle, bf.Data())
}

func handleMsgMhfUpdateGuacot(s *Session, p mhfpacket.MHFPacket) {
	pkt := p.(*mhfpacket.MsgMhfUpdateGuacot)
	changes := make(map[uint32][]byte, len(pkt.Goocoos))
	for _, g := range pkt.Goocoos {
		// A client that loaded a sparse list before the fix can still send
		// two different companions with the same ID. Never pick a winner.
		if _, duplicate := changes[g.Index]; duplicate || g.Index >= mhfpacket.MaxGoocooSlots {
			s.logger.Warn("Rejected duplicate or invalid goocoo slot", zap.Uint32("charID", s.charID), zap.Uint32("slot", g.Index))
			doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
			return
		}
		if g.Data1[0] == 0 {
			changes[g.Index] = nil
			continue
		}
		name := stringsupport.SJISToUTF8Lossy(bfutil.UpToNull(g.Name))
		if !s.validateNameInput("goocoo", name) {
			doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
			return
		}
		bf := byteframe.NewByteFrame()
		g.WriteEntry(bf)
		changes[g.Index] = bf.Data()
	}
	if err := s.server.goocooRepo.UpdateSlots(s.charID, changes); err != nil {
		s.logger.Error("Failed to update goocoo slots", zap.Uint32("charID", s.charID), zap.Error(err))
		doAckSimpleFail(s, pkt.AckHandle, make([]byte, 4))
		return
	}
	for index, data := range changes {
		if data != nil {
			dumpSaveData(s, data, fmt.Sprintf("goocoo-%d", index))
		}
	}
	doAckSimpleSucceed(s, pkt.AckHandle, make([]byte, 4))
}
