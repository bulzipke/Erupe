package mhfpacket

import (
	"errors"
	"fmt"

	"erupe-ce/common/byteframe"
	"erupe-ce/network"
	"erupe-ce/network/clientctx"
)

const (
	MaxGoocooSlots        = 5
	GoocooEntryHeaderSize = 4 + 22*2 + 2*4 + 1 // index, fields, name length
)

// Goocoo represents a single Goocoo (guacot) companion entry in an update packet.
type Goocoo struct {
	Index uint32
	Data1 [22]int16
	Data2 [2]uint32
	Name  []byte
}

// WriteEntry writes the record shared by UPDATE_GUACOT and both garden lists.
func (g *Goocoo) WriteEntry(bf *byteframe.ByteFrame) {
	bf.WriteUint32(g.Index)
	for _, value := range g.Data1 {
		bf.WriteInt16(value)
	}
	for _, value := range g.Data2 {
		bf.WriteUint32(value)
	}
	bf.WriteUint8(uint8(len(g.Name)))
	bf.WriteBytes(g.Name)
}

// MsgMhfUpdateGuacot represents the MSG_MHF_UPDATE_GUACOT
type MsgMhfUpdateGuacot struct {
	AckHandle  uint32
	EntryCount uint16
	Goocoos    []Goocoo
}

// Opcode returns the ID associated with this packet type.
func (m *MsgMhfUpdateGuacot) Opcode() network.PacketID {
	return network.MSG_MHF_UPDATE_GUACOT
}

// Parse parses the packet from binary
func (m *MsgMhfUpdateGuacot) Parse(bf *byteframe.ByteFrame, ctx *clientctx.ClientContext) error {
	m.AckHandle = bf.ReadUint32()
	m.EntryCount = bf.ReadUint16()
	bf.ReadUint16() // Zeroed
	if err := bf.Err(); err != nil {
		return err
	}
	if m.EntryCount > MaxGoocooSlots {
		return fmt.Errorf("goocoo count %d exceeds slot count %d", m.EntryCount, MaxGoocooSlots)
	}
	available := len(bf.DataFromCurrent()) / GoocooEntryHeaderSize
	if int(m.EntryCount) > available {
		return fmt.Errorf("goocoo count %d exceeds %d available entries", m.EntryCount, available)
	}
	m.Goocoos = make([]Goocoo, 0, int(m.EntryCount))
	for i := 0; i < int(m.EntryCount); i++ {
		var temp Goocoo
		temp.Index = bf.ReadUint32()
		for j := range temp.Data1 {
			temp.Data1[j] = bf.ReadInt16()
		}
		for j := range temp.Data2 {
			temp.Data2[j] = bf.ReadUint32()
		}
		temp.Name = bf.ReadBytes(uint(bf.ReadUint8()))
		m.Goocoos = append(m.Goocoos, temp)
	}
	return bf.Err()
}

// Build builds a binary packet from the current data.
func (m *MsgMhfUpdateGuacot) Build(bf *byteframe.ByteFrame, ctx *clientctx.ClientContext) error {
	return errors.New("NOT IMPLEMENTED")
}
