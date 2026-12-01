package channelserver

import (
	"sync"

	"erupe-ce/common/byteframe"
	cfg "erupe-ce/config"
	"erupe-ce/network"
	"erupe-ce/network/mhfpacket"
)

type presenceMember struct {
	session *Session
	parts   uint8 // User binaries actually published by this login, types 1 through 5.
}

// Each channel has its own roster. Never hold its mutex while queueing to a client.
type channelPresence struct {
	mu      sync.Mutex
	members map[uint32]presenceMember
}

func (ch *Server) usesChannelPresence() bool {
	return ch.erupeConfig != nil && ch.erupeConfig.RealClientMode == cfg.ZZ
}

func (r *channelPresence) login(s *Session) {
	id := s.charID
	s.peerMu.Lock()
	r.mu.Lock()
	if s.closed.Load() || id == 0 || r.members[id].session == s {
		r.mu.Unlock()
		s.peerMu.Unlock()
		return
	}
	previous := s.presenceID
	if r.members[previous].session == s {
		delete(r.members, previous)
	}
	if r.members == nil {
		r.members = make(map[uint32]presenceMember)
	}
	r.members[id] = presenceMember{session: s}
	s.presenceID = id
	s.knownPeers = nil
	r.mu.Unlock()
	s.peerMu.Unlock()
	if previous != 0 && previous != id {
		s.notifyPeers(previous, 0)
	}
	s.notifyPeers(id, 0)
}

func (r *channelPresence) leave(s *Session) {
	r.mu.Lock()
	id := s.presenceID
	s.presenceID = 0
	if r.members[id].session != s {
		r.mu.Unlock()
		return
	}
	delete(r.members, id)
	r.mu.Unlock()
	s.notifyPeers(id, 0)
}

func (r *channelPresence) setBinary(s *Session, pkt *mhfpacket.MsgSysSetUserBinary) {
	id := s.charID
	r.mu.Lock()
	member := r.members[id]
	if member.session != s || s.closed.Load() {
		r.mu.Unlock()
		return
	}
	s.server.userBinary.Set(id, pkt.BinaryType, pkt.RawDataPayload)
	member.parts |= 1 << pkt.BinaryType
	r.members[id] = member
	r.mu.Unlock()
	s.notifyPeers(id, pkt.BinaryType)
}

func (s *Session) appendPeerPacket(b *byteframe.ByteFrame, pkt mhfpacket.MHFPacket) {
	b.WriteUint16(uint16(pkt.Opcode()))
	_ = pkt.Build(b, s.clientContext)
}

func (s *Session) appendPeer(b *byteframe.ByteFrame, id uint32, member presenceMember) {
	s.knownPeers[id] = member.session
	s.appendPeerPacket(b, &mhfpacket.MsgSysInsertUser{CharID: id})
	for kind := uint8(1); kind <= 5; kind++ {
		if member.parts&(1<<kind) != 0 {
			s.appendPeerPacket(b, &mhfpacket.MsgSysNotifyUserBinary{CharID: id, BinaryType: kind})
		}
	}
}

// First entry and !reload both need the current roster before existing objects
// in the same frame. Subsequent stage changes send only the object list.
func (s *Session) sendStagePresence(objects []byte) {
	s.peerMu.Lock()
	defer s.peerMu.Unlock()
	if s.knownPeers != nil {
		s.QueueSend(objects)
		return
	}
	b := byteframe.NewByteFrame()
	r := &s.server.presence
	r.mu.Lock()
	if r.members[s.presenceID].session != s {
		r.mu.Unlock()
		s.QueueSend(objects)
		return
	}
	s.knownPeers = make(map[uint32]*Session, len(r.members))
	for id, member := range r.members {
		if member.session != s && !member.session.closed.Load() {
			s.appendPeer(b, id, member)
		}
	}
	r.mu.Unlock()
	b.WriteBytes(objects)
	s.QueueSend(b.Data())
}

func (s *Session) notifyPeers(id uint32, kind uint8) {
	for _, peer := range s.server.sessionSnapshot() {
		if peer != s {
			peer.sendPeerChange(s, id, kind)
		}
	}
}

// While the client removes its old users and objects, login, logout and data
// changes still update the channel roster. The second reload frame reads it anew.
func (s *Session) clearPresenceForReload(b *byteframe.ByteFrame) {
	s.peerMu.Lock()
	defer s.peerMu.Unlock()
	for id := range s.knownPeers {
		s.appendPeerPacket(b, &mhfpacket.MsgSysDeleteUser{CharID: id})
	}
	s.knownPeers = nil
	b.WriteUint16(uint16(network.MSG_SYS_END))
	s.QueueSend(b.Data())
}

func (s *Session) sendPeerChange(source *Session, id uint32, kind uint8) {
	s.peerMu.Lock()
	defer s.peerMu.Unlock()
	if s.knownPeers == nil || s.closed.Load() {
		return
	}
	r := &s.server.presence
	r.mu.Lock()
	if id == s.presenceID || r.members[s.presenceID].session != s {
		r.mu.Unlock()
		return
	}
	member := r.members[id]
	r.mu.Unlock()
	b := byteframe.NewByteFrame()
	// Re-read membership at delivery. A late logout must not remove a replacement
	// session, and a join already included in this socket's snapshot needs no insert.
	if old := s.knownPeers[id]; old != member.session {
		if old != nil {
			s.appendPeerPacket(b, &mhfpacket.MsgSysDeleteUser{CharID: id})
			delete(s.knownPeers, id)
		}
		if member.session != nil {
			s.appendPeer(b, id, member)
		}
	} else if kind != 0 && member.session == source {
		s.appendPeerPacket(b, &mhfpacket.MsgSysNotifyUserBinary{CharID: id, BinaryType: kind})
	}
	if len(b.Data()) != 0 {
		s.QueueSend(b.Data())
	}
}
