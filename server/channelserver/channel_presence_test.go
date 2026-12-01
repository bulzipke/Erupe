package channelserver

import (
	"bytes"
	"encoding/binary"
	"slices"
	"sync"
	"testing"
	"time"

	"erupe-ce/common/stringstack"
	cfg "erupe-ce/config"
	"erupe-ce/network"
	"erupe-ce/network/mhfpacket"
)

func presenceTestServer(world uint8) *Server {
	ch, _, _, _ := setupLogoutServer()
	ch.worldType = world
	ch.erupeConfig.RealClientMode = cfg.ZZ
	ch.erupeConfig.GameplayOptions.AllowAccountMultiSession = true
	ch.userRepo = &mockUserRepoGacha{}
	return ch
}

func TestChannelPresenceDisconnectAndRoomTransfer(t *testing.T) {
	t.Run("Normal", func(t *testing.T) { checkPresenceTransfer(t, 1, "sl1Ns200p0a0u0", "sl2Ls210p1a0u0") })
	t.Run("Volpakkun", func(t *testing.T) { checkPresenceTransfer(t, 6, "sl1Ns462p0a0u0", "sl2Ls465p1a0u0") })
}

func checkPresenceTransfer(t *testing.T, world uint8, plaza, room string) {
	t.Helper()
	ch := presenceTestServer(world)
	connect := func(id uint32) *Session {
		s := setupTransitSession(0, ch, "127.0.0.1")
		s.stageMoveStack = stringstack.New()
		loginPresenceTestPlayer(t, s, id)
		return s
	}
	disconnect := func(s *Session) {
		t.Helper()
		completed := false
		s.captureCleanup = func() { completed = true }
		logoutPlayer(s)
		if !completed {
			t.Fatal("logout did not complete the save and guild cleanup phases")
		}
	}
	host := connect(11)
	handleMsgSysEnterStage(host, &mhfpacket.MsgSysEnterStage{StageID: plaza})
	presenceWireEvents(t, host)
	late := connect(12)
	transient := connect(13)
	// A full room rejects the first entry on either type of land.
	full := NewStage(room)
	full.maxPlayers = 1
	full.clients[host] = host.charID
	ch.stages.Store(room, full)
	handleMsgSysEnterStage(late, &mhfpacket.MsgSysEnterStage{StageID: room})
	if late.stage != nil || len(presenceWireEvents(t, late)) != 0 {
		t.Fatal("rejected room delivered peers")
	}
	ch.stages.CompareAndDelete(room, full)
	disconnect(transient)
	handleMsgSysSetUserBinary(host, &mhfpacket.MsgSysSetUserBinary{BinaryType: 1, RawDataPayload: []byte("leader\x00")})
	if len(presenceWireEvents(t, late)) != 0 {
		t.Fatal("subscription opened before successful entry")
	}
	handleMsgSysCreateStage(host, &mhfpacket.MsgSysCreateStage{StageID: room, PlayerCount: 4})
	handleMsgSysEnterStage(host, &mhfpacket.MsgSysEnterStage{StageID: room})
	handleMsgSysEnterStage(late, &mhfpacket.MsgSysEnterStage{StageID: room})
	want := []presenceWireEvent{{uint16(network.MSG_SYS_INSERT_USER), 11, 0}, {uint16(network.MSG_SYS_NOTIFY_USER_BINARY), 11, 1}}
	if got := presenceWireEvents(t, late); !slices.Equal(got, want) {
		t.Fatalf("direct room entry got %v, want %v", got, want)
	}
	handleMsgSysEnterStage(late, &mhfpacket.MsgSysEnterStage{StageID: plaza})
	if got := presenceWireEvents(t, late); len(got) != 0 {
		t.Fatalf("second entry repeated roster %v", got)
	}
	replacement := connect(11)
	want = []presenceWireEvent{{uint16(network.MSG_SYS_DELETE_USER), 11, 0}, {uint16(network.MSG_SYS_INSERT_USER), 11, 0}}
	if got := presenceWireEvents(t, late); !slices.Equal(got, want) {
		t.Fatalf("replacement got %v, want %v", got, want)
	}
	disconnect(host)
	handleMsgSysSetUserBinary(replacement, &mhfpacket.MsgSysSetUserBinary{BinaryType: 1, RawDataPayload: []byte("current\x00")})
	want = []presenceWireEvent{{uint16(network.MSG_SYS_NOTIFY_USER_BINARY), 11, 1}}
	if got := presenceWireEvents(t, late); !slices.Equal(got, want) {
		t.Fatalf("late old logout / new update got %v", got)
	}
	disconnect(replacement)
	want = []presenceWireEvent{{uint16(network.MSG_SYS_DELETE_USER), 11, 0}}
	if got := presenceWireEvents(t, late); !slices.Equal(got, want) {
		t.Fatalf("current logout got %v", got)
	}
}

func loginPresenceTestPlayer(t *testing.T, s *Session, id uint32) {
	t.Helper()
	handleMsgSysLogin(s, &mhfpacket.MsgSysLogin{CharID0: id, LoginTokenString: "test-token"})
	if s.charID != id || s.closed.Load() {
		t.Fatal("login did not complete")
	}
}

func TestChannelPresenceReloadReadsCurrentRoster(t *testing.T) {
	setupCommandsMap(true)
	ch := presenceTestServer(1)
	ch.erupeConfig.CommandPrefix = "!"
	reader := setupTransitSession(0, ch, "127.0.0.1")
	old := setupTransitSession(0, ch, "127.0.0.1")
	next := setupTransitSession(0, ch, "127.0.0.1")
	loginPresenceTestPlayer(t, reader, 11)
	loginPresenceTestPlayer(t, old, 12)
	handleMsgSysEnterStage(reader, &mhfpacket.MsgSysEnterStage{StageID: "sl1Ns200p0a0u0"})
	presenceWireEvents(t, reader)
	done := make(chan struct{})
	go func() {
		defer close(done)
		parseChatCommand(reader, "!reload")
	}()
	timeout := time.After(5 * time.Second)
	cleared := false
	for !cleared {
		select {
		case frame := <-reader.sendPackets:
			if len(frame.data) >= 6 && binary.BigEndian.Uint16(frame.data) == uint16(network.MSG_SYS_DELETE_USER) {
				if len(frame.data) != 8 || binary.BigEndian.Uint32(frame.data[2:]) != 12 || binary.BigEndian.Uint16(frame.data[6:]) != uint16(network.MSG_SYS_END) {
					t.Fatalf("reload removed users outside the visible roster: %x", frame.data)
				}
				cleared = true
			}
		case <-timeout:
			t.Fatal("timed out waiting for the reload clear")
		}
	}
	logoutPlayer(old)
	loginPresenceTestPlayer(t, next, 13)
	handleMsgSysSetUserBinary(next, &mhfpacket.MsgSysSetUserBinary{BinaryType: 1, RawDataPayload: []byte("new\x00")})
	<-done
	want := []presenceWireEvent{{uint16(network.MSG_SYS_INSERT_USER), 13, 0}, {uint16(network.MSG_SYS_NOTIFY_USER_BINARY), 13, 1}}
	if got := presenceWireEvents(t, reader); !slices.Equal(got, want) {
		t.Fatalf("reload delivered %v, want %v", got, want)
	}
}

type presenceWireEvent struct {
	op   uint16
	id   uint32
	kind byte
}

// Stage ACKs, object frames and login responses are separate from these notifications.
func presenceWireEvents(t *testing.T, s *Session) []presenceWireEvent {
	t.Helper()
	var result []presenceWireEvent
	for len(s.sendPackets) != 0 {
		packet := (<-s.sendPackets).data
		for len(packet) >= 2 {
			op := binary.BigEndian.Uint16(packet)
			size := 6
			switch op {
			case uint16(network.MSG_SYS_INSERT_USER), uint16(network.MSG_SYS_DELETE_USER):
			case uint16(network.MSG_SYS_NOTIFY_USER_BINARY):
				size = 7
			default:
				packet = nil
				continue
			}
			if len(packet) < size {
				t.Fatalf("short presence packet %x", packet)
			}
			event := presenceWireEvent{op: op, id: binary.BigEndian.Uint32(packet[2:])}
			if size == 7 {
				event.kind = packet[6]
			}
			result = append(result, event)
			packet = packet[size:]
		}
	}
	return result
}

func TestChannelPresenceFirstEntryFourPlayers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		game  uint16
		plaza string
		world uint8
		mode  cfg.Mode
	}{
		{"Normal", 0, "sl1Ns200p0a0u0", 1, cfg.ZZ},
		{"Partnya", 2, "sl1Ns462p0a0u0", 6, cfg.ZZ},
		{"Volpakkun", 4, "sl1Ns462p0a0u0", 6, cfg.ZZ},
		{"LegacyNormal", 0, "sl1Ns200p0a0u0", 1, cfg.G10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ch := presenceTestServer(tc.world)
			ch.erupeConfig.RealClientMode = tc.mode
			ch.mezFesMinigame = tc.game
			var players [4]*Session
			for i := range players {
				players[i] = setupTransitSession(0, ch, "127.0.0.1")
			}
			payloads := [][]byte{[]byte("hunter\x00"), make([]byte, 208), make([]byte, 384)}
			for i, s := range players {
				loginPresenceTestPlayer(t, s, uint32(10+i))
				for k, data := range payloads {
					handleMsgSysSetUserBinary(s, &mhfpacket.MsgSysSetUserBinary{BinaryType: uint8(k + 1), RawDataPayload: data})
				}
			}
			for _, s := range players {
				events := presenceWireEvents(t, s)
				if tc.mode != cfg.ZZ {
					if len(events) != 12 {
						t.Fatalf("legacy pre-entry notifications = %d, want 12", len(events))
					}
				} else if len(events) != 0 {
					t.Fatalf("before entry, got %v", events)
				}
			}
			for i, s := range players {
				const entryHandle = 73
				handleMsgSysEnterStage(s, &mhfpacket.MsgSysEnterStage{StageID: tc.plaza, AckHandle: entryHandle})
				if s.stage == nil || s.stage.id != tc.plaza {
					t.Fatal("stage admission failed")
				}
				if len(s.sendPackets) < 2 {
					t.Fatal("missing stage cleanup or admission ACK")
				}
				cleanup, ack := (<-s.sendPackets).data, (<-s.sendPackets).data
				if len(cleanup) != 2 || binary.BigEndian.Uint16(cleanup) != uint16(network.MSG_SYS_CLEANUP_OBJECT) ||
					len(ack) < 8 || binary.BigEndian.Uint16(ack) != uint16(network.MSG_SYS_ACK) ||
					binary.BigEndian.Uint32(ack[2:]) != entryHandle || ack[7] != 0 {
					t.Fatalf("expected cleanup and successful admission before the roster, got %x %x", cleanup, ack)
				}
				adds := map[uint32]int{}
				parts := map[uint32]uint8{}
				for _, e := range presenceWireEvents(t, s) {
					if e.op == uint16(network.MSG_SYS_INSERT_USER) {
						adds[e.id]++
						continue
					}
					if e.op != uint16(network.MSG_SYS_NOTIFY_USER_BINARY) || adds[e.id] != 1 {
						t.Fatalf("invalid initial sequence: %+v", e)
					}
					parts[e.id] |= 1 << e.kind
				}
				for j, p := range players {
					want := j != i && (tc.mode == cfg.ZZ || j < i)
					if want && (adds[p.charID] != 1 || parts[p.charID] != 14) {
						t.Fatalf("player %d sees %d: adds %v, parts %v", i, j, adds, parts)
					}
					if !want && adds[p.charID] != 0 {
						t.Fatalf("unexpected player %d in initial roster: %v", j, adds)
					}
				}
			}
			handleMsgSysSetUserBinary(players[0], &mhfpacket.MsgSysSetUserBinary{BinaryType: 1, RawDataPayload: []byte("new\x00")})
			for _, s := range players[1:] {
				events := presenceWireEvents(t, s)
				if len(events) != 1 || events[0] != (presenceWireEvent{uint16(network.MSG_SYS_NOTIFY_USER_BINARY), 10, 1}) {
					t.Fatalf("live name update %v", events)
				}
				handleMsgSysGetUserBinary(s, &mhfpacket.MsgSysGetUserBinary{AckHandle: 1, CharID: 10, BinaryType: 1})
				if got := mezFesSearchAck(t, s); !bytes.Equal(got, []byte("new\x00")) {
					t.Fatalf("stale name %q", got)
				}
			}
		})
	}
}

func TestChannelPresenceFirstEntryWhilePeerLogsIn(t *testing.T) {
	t.Run("Normal", func(t *testing.T) { checkConcurrentPresence(t, 1, "sl1Ns200p0a0u0") })
	t.Run("Festival", func(t *testing.T) { checkConcurrentPresence(t, 6, "sl1Ns462p0a0u0") })
}

func checkConcurrentPresence(t *testing.T, world uint8, plaza string) {
	t.Helper()
	ch := presenceTestServer(world)
	a := setupTransitSession(0, ch, "127.0.0.1")
	b := setupTransitSession(0, ch, "127.0.0.1")
	loginPresenceTestPlayer(t, a, 11)
	presenceWireEvents(t, a)
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		handleMsgSysEnterStage(a, &mhfpacket.MsgSysEnterStage{StageID: plaza})
	}()
	go func() {
		defer wg.Done()
		<-start
		handleMsgSysLogin(b, &mhfpacket.MsgSysLogin{CharID0: 12, LoginTokenString: "test-token"})
		handleMsgSysSetUserBinary(b, &mhfpacket.MsgSysSetUserBinary{BinaryType: 1, RawDataPayload: []byte("name\x00")})
	}()
	close(start)
	wg.Wait()
	var adds, updates int
	for _, e := range presenceWireEvents(t, a) {
		if e.id != 12 {
			t.Fatalf("unexpected sender %+v", e)
		}
		if e.op == uint16(network.MSG_SYS_INSERT_USER) {
			adds++
		} else if e.kind == 1 && adds == 1 {
			updates++
		} else {
			t.Fatalf("unexpected order %+v", e)
		}
	}
	if adds != 1 || updates == 0 {
		t.Fatalf("lost or duplicated peer: %d logins, %d updates", adds, updates)
	}
}
