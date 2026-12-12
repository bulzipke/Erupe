package channelserver

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"erupe-ce/common/byteframe"
	"erupe-ce/common/stringsupport"
	"erupe-ce/network/mhfpacket"
)

func gardenBird(i uint32) mhfpacket.Goocoo {
	return mhfpacket.Goocoo{
		Index: i, Data1: [22]int16{8, int16(i), -10},
		Data2: [2]uint32{100, 200 + i}, Name: []byte{'A' + byte(i), 0},
	}
}

func gardenRecord(g mhfpacket.Goocoo) []byte {
	frame := byteframe.NewByteFrame()
	g.WriteEntry(frame)
	return frame.Data()
}

// Both list responses use the same entry layout as the update packet.
func parseGardenSlots(t *testing.T, payload []byte) []mhfpacket.Goocoo {
	t.Helper()
	frame := byteframe.NewByteFrameFromBytes(append(make([]byte, 4), payload...))
	var packet mhfpacket.MsgMhfUpdateGuacot
	if err := packet.Parse(frame, nil); err != nil || len(frame.DataFromCurrent()) != 0 {
		t.Fatalf("invalid goocoo list: err=%v remaining=%d", err, len(frame.DataFromCurrent()))
	}
	return packet.Goocoos
}

// ZZ first reuses a vacant record. Otherwise it assigns the list length.
func nextGardenSlot(list []mhfpacket.Goocoo) uint32 {
	for _, g := range list {
		if g.Data1[0] == 0 {
			return g.Index
		}
	}
	return uint32(len(list))
}

func TestGoocooRefillAfterSlotZeroCleared(t *testing.T) {
	server := createMockServer()
	mock := newMockGoocooRepo()
	server.goocooRepo = mock
	session := createMockSession(1, server)
	save := func(entries ...mhfpacket.Goocoo) {
		t.Helper()
		handleMsgMhfUpdateGuacot(session, &mhfpacket.MsgMhfUpdateGuacot{AckHandle: 1, Goocoos: entries})
		if ack := readAck(t, session); ack.ErrorCode != 0 {
			t.Fatal("save failed")
		}
	}
	load := func() []mhfpacket.Goocoo {
		t.Helper()
		handleMsgMhfEnumerateGuacot(session, &mhfpacket.MsgMhfEnumerateGuacot{AckHandle: 2})
		ack := readAck(t, session)
		if ack.ErrorCode != 0 {
			t.Fatal("enumeration failed")
		}
		return parseGardenSlots(t, ack.Payload)
	}
	first, last := gardenBird(0), gardenBird(4)
	last.Name = append(stringsupport.UTF8ToSJIS("안테나"), 0)
	save(first, gardenBird(1), gardenBird(2), gardenBird(3), last)

	// When parting, the client can still send the previous name and stats.
	first.Data1[0] = 0
	save(first)
	if mock.slots[0] != nil {
		t.Fatal("parting did not clear slot 0")
	}
	next := nextGardenSlot(load())
	if next != 0 {
		t.Fatalf("refill chose occupied slot %d instead of vacant slot 0", next)
	}
	replacement := gardenBird(next)
	replacement.Name = []byte("New\x00")
	last.Data1[1]++
	save(last, replacement)
	want := []mhfpacket.Goocoo{replacement, gardenBird(1), gardenBird(2), gardenBird(3), last}
	if got := load(); !reflect.DeepEqual(got, want) {
		t.Fatalf("reloaded garden: got %+v, want %+v", got, want)
	}
}

type goocooGardenHouse struct{ *mockHouseRepoForItems }

func (goocooGardenHouse) GetHouseContents(uint32) ([]byte, []byte, []byte, []byte, []byte, []byte, []byte, error) {
	return nil, nil, make([]byte, 20), nil, nil, nil, []byte{1, 2, 3}, nil
}

func TestGoocooSlotLayouts(t *testing.T) {
	for mask := 0; mask < 1<<mhfpacket.MaxGoocooSlots; mask++ {
		t.Run(fmt.Sprintf("%05b", mask), func(t *testing.T) {
			server := createMockServer()
			mock := newMockGoocooRepo()
			server.goocooRepo = mock
			server.houseRepo = goocooGardenHouse{newMockHouseRepoForItems()}
			session := createMockSession(1, server)
			count, next := 0, len(mock.slots)
			for i := range mock.slots {
				if mask&(1<<i) != 0 {
					mock.slots[i] = gardenRecord(gardenBird(uint32(i)))
					count = i + 1
				} else if next == len(mock.slots) {
					next = i
				}
			}
			handleMsgMhfEnumerateGuacot(session, &mhfpacket.MsgMhfEnumerateGuacot{AckHandle: 1})
			ack := readAck(t, session)
			if ack.ErrorCode != 0 || mock.loadedID != 1 {
				t.Fatal("owner enumeration failed")
			}
			list := parseGardenSlots(t, ack.Payload)
			if len(list) != count || nextGardenSlot(list) != uint32(next) {
				t.Fatalf("count=%d, next=%d, want %d/%d", len(list), nextGardenSlot(list), count, next)
			}
			for i, g := range list {
				want := mock.slots[i]
				if want == nil {
					want = make([]byte, 58)
					want[3], want[56] = byte(i), 1 // empty slot ID and NUL-terminated name
				}
				if !bytes.Equal(gardenRecord(g), want) {
					t.Fatalf("slot %d changed during enumeration", i)
				}
			}
			handleMsgMhfLoadHouse(session, &mhfpacket.MsgMhfLoadHouse{AckHandle: 2, CharID: 2, Destination: 10})
			visit := readAck(t, session)
			if visit.ErrorCode != 0 || mock.loadedID != 2 || !bytes.Equal(visit.Payload, append([]byte{1, 2, 3}, ack.Payload...)) || mock.updates != 0 {
				t.Fatal("visiting a garden must return the owner's complete list without writing")
			}
		})
	}
}

func TestGoocooRejectsWholeUpdate(t *testing.T) {
	clear := gardenBird(1)
	clear.Data1[0] = 0
	other := gardenBird(4)
	other.Name = []byte("New\x00")
	invalid := gardenBird(2)
	invalid.Name = []byte{0}
	for _, tc := range []struct {
		name    string
		entries []mhfpacket.Goocoo
	}{
		{"duplicate", []mhfpacket.Goocoo{gardenBird(1), gardenBird(2), gardenBird(3), gardenBird(4), other}},
		{"clear then save same slot", []mhfpacket.Goocoo{clear, gardenBird(1)}},
		{"invalid slot", []mhfpacket.Goocoo{clear, gardenBird(5)}},
		{"invalid name", []mhfpacket.Goocoo{clear, invalid}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := createMockServer()
			mock := newMockGoocooRepo()
			server.goocooRepo = mock
			session := createMockSession(1, server)
			handleMsgMhfUpdateGuacot(session, &mhfpacket.MsgMhfUpdateGuacot{AckHandle: 3, Goocoos: tc.entries})
			if ack := readAck(t, session); ack.ErrorCode == 0 || ack.AckHandle != 3 || mock.updates != 0 {
				t.Fatalf("ack=%+v, writes=%d", ack, mock.updates)
			}
		})
	}
}

func TestGoocooErrorsFailRequest(t *testing.T) {
	server := createMockServer()
	mock := newMockGoocooRepo()
	server.goocooRepo = mock
	server.houseRepo = goocooGardenHouse{newMockHouseRepoForItems()}
	session := createMockSession(1, server)
	mock.slots[0] = gardenRecord(gardenBird(0))
	mock.loadErr = errors.New("read failure")
	for _, last := range [][]byte{nil, {0x01}, gardenRecord(gardenBird(3)), append(gardenRecord(gardenBird(4)), 0)} {
		mock.slots[4] = last
		handleMsgMhfEnumerateGuacot(session, &mhfpacket.MsgMhfEnumerateGuacot{AckHandle: 4})
		if ack := readAck(t, session); ack.ErrorCode == 0 || len(ack.Payload) != 0 {
			t.Fatal("partial list returned on error")
		}
		handleMsgMhfLoadHouse(session, &mhfpacket.MsgMhfLoadHouse{AckHandle: 5, CharID: 1, Destination: 10})
		if ack := readAck(t, session); ack.ErrorCode == 0 {
			t.Fatal("partial garden returned on error")
		}
		mock.loadErr = nil
	}
	mock.updateErr = errors.New("write failure")
	handleMsgMhfUpdateGuacot(session, &mhfpacket.MsgMhfUpdateGuacot{AckHandle: 6, Goocoos: []mhfpacket.Goocoo{gardenBird(0), gardenBird(1)}})
	if ack := readAck(t, session); ack.ErrorCode == 0 || mock.updates != 1 {
		t.Fatalf("ack=%+v, writes=%d", ack, mock.updates)
	}
}
