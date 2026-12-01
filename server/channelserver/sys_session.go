package channelserver

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"erupe-ce/common/mhfcourse"
	"fmt"
	"io"
	"net"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"erupe-ce/common/byteframe"
	"erupe-ce/common/savejournal"
	"erupe-ce/common/stringstack"
	"erupe-ce/network"
	"erupe-ce/network/clientctx"
	"erupe-ce/network/mhfpacket"
	"erupe-ce/network/pcap"

	"go.uber.org/zap"
)

type packet struct {
	data        []byte
	nonBlocking bool
	sent        chan error      // Optional receipt after the socket write, never a render ACK.
	sendContext context.Context // Do not emit an expired one-time notice later.
}

// Session holds state for the channel server connection.
type Session struct {
	sync.Mutex
	logger                      *zap.Logger
	server                      *Server
	rawConn                     net.Conn
	cryptConn                   network.Conn
	sendPackets                 chan packet
	mercenaryCasts              mercenaryCastGroup // Owned by the receive loop.
	mercenaryConsent            mercenaryConsent   // Guarded by Session.Mutex.
	mercenaryDeparture          mercenaryDeparture // Guarded by lifecycleMu.
	pendingMercenaryCompanion   mercenaryCompanion // Guarded by lifecycleMu.
	clientContext               *clientctx.ClientContext
	lastPacketMu                sync.RWMutex
	lastPacket                  time.Time
	questDeliveryListMu         sync.Mutex
	questDeliveryList           *questDeliveryListSnapshot
	questClientCache            *questClientCacheTransfer // Immutable transfer, guarded by questDeliveryListMu.
	questDeliveryListEpoch      uint64                    // Owned only under questDeliveryListMu.
	questDeliveryDeparture      atomic.Pointer[questDeliveryDeparture]
	questDeliveryReceipt        atomic.Pointer[questDeliveryReceipt]
	questAccessSnapshot         atomic.Pointer[QuestAccessSnapshot]
	questLicenseStarterPending  questLicenseStarterPending
	questLicenseClientInventory atomic.Pointer[questLicenseClientInventory]

	objectID    uint16
	objectIndex uint16
	loaded      bool
	presenceID  uint32              // Character published by this socket, guarded by the channel presence mutex.
	peerMu      sync.Mutex          // Orders the initial roster and subsequent presence packets on this socket.
	knownPeers  map[uint32]*Session // Nil until the first accepted stage entry; guarded by peerMu.

	stage                  *Stage
	reservationStage       *Stage // Required for the stateful MsgSysUnreserveStage packet.
	stagePass              string // Temporary storage
	prevGuildID            uint32 // Stores the last GuildID used in InfoGuild
	charID                 uint32
	userID                 uint32
	clientLang             string // Per-session language preference; empty = use server default
	cachedI18n             *i18n  // Lazily populated by I18n(); invalidated on SetLang
	cachedI18nLang         string // Lang the cachedI18n was built for
	collabEvent            string // Random collaboration selected for this login session.
	collabRotationAcquired bool
	mezFesRotationAcquired bool
	mezFesMinigame         uint16
	// Accessed by the ordered session packet handler only.
	mezWalletLoaded        bool
	mezUnseenGP            int
	mezNotice              []string
	mezChatReady           bool
	mezLoginNotice         []string
	logKey                 []byte
	sessionStart           int64
	courses                []mhfcourse.Course
	token                  string
	dashboardCoinSessionID string // Connection lease retained until the final logout save.
	kqf                    []byte
	kqfOverride            bool

	playtime     uint32
	playtimeTime time.Time

	semaphore     *Semaphore // Required for the stateful MsgSysUnreserveStage packet.
	semaphoreMode bool
	semaphoreID   []uint16

	// A stack containing the stage movement history (push on enter/move, pop on back)
	stageMoveStack *stringstack.StringStack

	// Accumulated index used for identifying mail for a client
	// I'm not certain why this is used, but since the client is sending it
	// I want to rely on it for now as it might be important later.
	mailAccIndex uint8
	// Contains the mail list that maps accumulated indexes to mail IDs
	mailList []int

	// currentBeadIndex is the bead slot selected by the player via MsgMhfSetKiju.
	// A value of -1 means no bead is currently assigned this session.
	currentBeadIndex int
	// divaRewardClaims await item/GP persistence. Guarded by Session.Mutex.
	divaRewardClaims        map[uint32]DivaRewardOffer
	festaPersonalOfferEvent atomic.Uint32
	festaGuildOfferEvent    atomic.Uint32
	divaTacticsRun          divaInterceptionRun // Guarded by lifecycleMu; survives return to town.
	divaBattleRun           divaBattleSongRun   // Guarded by lifecycleMu; survives return to town.

	Name          string
	closed        atomic.Bool
	hidden        atomic.Bool // Set via MsgSysHideClient; excludes this session from MsgSysEnumerateClient's "All" results.
	questHadParty atomic.Bool // Sticky for one quest; prevents party hunts from entering solo time rankings.
	// One guild investigation submission may follow a successful tower progress
	// packet. Cleared at the next quest departure and consumed by PostTenrouirai.
	towerMissionSubmissionReady atomic.Bool
	towerDaily                  towerDailySession
	questRunState               atomic.Uint32 // Packed quest ID and runtime normal/HC selection for the active quest.
	// questConquestLevelState retains the runtime Conquest level until the
	// matching result log arrives. The client returns to town before sending
	// that log, so this state deliberately outlives the live quest-stage state.
	// Layout: quest ID in the upper 16 bits and level in the lower 16 bits.
	questConquestLevelState atomic.Uint32
	// questWeaponState retains the weapon class captured at quest-stage entry
	// until the matching result log arrives. The client returns to town before
	// sending that log, so endQuestRun must not clear it. Layout: quest ID in the
	// upper 16 bits and weapon type + 1 in the low byte (zero means unknown).
	questWeaponState atomic.Uint32
	// Guarded by lifecycleMu. The generation stops a slow database result from
	// an older departure overwriting a newer quest's snapshot. A ZZ first entry
	// waits in pendingStage only when the validated setup has not arrived yet.
	questWeaponGeneration        uint64
	towerGemNoticeThrough        int64
	towerSettlementGeneration    uint64 // Receipt identity retained on SQL failure.
	towerSettlementRunID         string
	towerDepartureEvent          TowerEvent // Guarded by lifecycleMu; survives return to town.
	towerDepartureStarted        time.Time
	towerDepartureGeneration     uint64
	towerProgressGeneration      uint64    // Last quest departure credited to Tower; guarded by lifecycleMu.
	towerMissionGeneration       uint64    // Last quest departure that recorded a guild investigation submission; guarded by lifecycleMu.
	towerMissionBlock            uint8     // Zone of the accepted Tower run, guarded by lifecycleMu.
	towerMissionDayStart         time.Time // Noon-JST day of the accepted run, guarded by lifecycleMu.
	towerGuardianRunID           string    // Quest-stage receipt token, retained through return to town.
	towerGuardianQuestID         uint16    // Validated quest setup tied to that receipt.
	questWeaponPendingGeneration uint64
	questWeaponPendingStage      string
	// Server-qualified final-route receipt, protected by lifecycleMu. Receiving
	// CARAVAN_MY_SCORE cannot create it. Native runs use the durable report join.
	palloneReceipt          *PalloneRunReceipt
	palloneRun              *palloneRunState
	palloneDeparture        *palloneDeparturePlan
	palloneDepartureStarted time.Time
	palloneRewardClaims     map[uint32]PalloneRewardOffer // Guarded by Session.Mutex.
	palloneRewardPages      map[string][]PalloneRewardOffer
	// Live quest run, published to the dashboard. Set on entering a quest stage
	// and cleared on leaving one; the title is resolved once here rather than on
	// every dashboard poll, which would re-read the quest file each time.
	activeQuestID        atomic.Uint32
	activeQuestStart     atomic.Int64 // unix seconds, 0 when not in a quest
	activeQuestName      atomic.Value // string
	integrityMu          sync.Mutex
	integrityRelease     func()
	clientEnv            atomic.Uint32 // last recorded client environment report: clientEnvSeen | debugger | tools, 0 until the first
	closeOnce            sync.Once
	logoutOnce           sync.Once
	lifecycleMu          sync.Mutex
	done                 chan struct{}
	dailyCoinsDone       chan struct{} // Guarded by Session.Mutex; logout waits for final settlement.
	dailyCoinsClosedAt   atomic.Int64
	dailyStampsOnce      sync.Once
	dailyStampRights     atomic.Uint32
	cafeBonusDone        chan struct{} // Guarded by Session.Mutex; logout waits for the worker.
	dashboardNoticesDone chan struct{} // Guarded by Session.Mutex.
	cafeTimeStart        atomic.Int64  // Unix start of the session time not yet in characters.cafe_time.
	cafeCourse           atomic.Bool   // Net cafe course (30) active, mirrored from courses for the worker.
	cafeCapNoticeDay     string        // Worker-owned: day the N point cap notice was sent.
	ackMu                sync.Mutex
	ackStart             map[uint32]time.Time
	captureConn          *pcap.RecordingConn // non-nil when capture is active
	captureCleanup       func()              // Called on session close to flush/close capture file
	// Packets and quest events since this session's previous journaled save.
	saveActivity savejournal.Activity
}

// NewSession creates a new Session type.
func NewSession(server *Server, conn net.Conn) *Session {
	var cryptConn network.Conn = network.NewCryptConn(conn, server.erupeConfig.RealClientMode, server.logger.Named(conn.RemoteAddr().String()))

	cryptConn, captureConn, captureCleanup := startCapture(server, cryptConn, conn.RemoteAddr(), pcap.ServerTypeChannel)

	s := &Session{
		logger:           server.logger.Named(conn.RemoteAddr().String()),
		server:           server,
		rawConn:          conn,
		cryptConn:        cryptConn,
		sendPackets:      make(chan packet, 20),
		clientContext:    &clientctx.ClientContext{RealClientMode: server.erupeConfig.RealClientMode},
		lastPacket:       time.Now(),
		done:             make(chan struct{}),
		objectID:         server.getObjectId(),
		sessionStart:     TimeAdjusted().Unix(),
		stageMoveStack:   stringstack.New(),
		ackStart:         make(map[uint32]time.Time),
		semaphoreID:      make([]uint16, 2),
		captureConn:      captureConn,
		captureCleanup:   captureCleanup,
		currentBeadIndex: -1,
	}
	s.cafeTimeStart.Store(s.sessionStart)
	return s
}

// Lang returns the session's effective language code, falling back to the
// server's globally configured language when no per-user preference has been
// loaded. Callers should use this instead of reading erupeConfig.Language
// directly so that later phases can route localized content per session.
func (s *Session) Lang() string {
	s.Lock()
	lang := s.clientLang
	s.Unlock()
	if lang != "" {
		return lang
	}
	return s.server.erupeConfig.Language
}

// SetLang updates the session's in-memory language preference. Persistence
// to the database is the caller's responsibility (via userRepo.SetLanguage).
// The cached i18n table is invalidated so the next I18n() call rebuilds
// against the new language.
func (s *Session) SetLang(lang string) {
	s.Lock()
	s.clientLang = lang
	s.cachedI18n = nil
	s.cachedI18nLang = ""
	s.Unlock()
}

// I18n returns the i18n string table resolved against this session's
// effective language (see Lang). The first call materializes the table via
// getLangStringsFor and the result is cached on the session so hot-path
// handlers (chat, mail, timer tick broadcasts) do not pay the allocation on
// every packet. SetLang invalidates the cache.
func (s *Session) I18n() *i18n {
	s.Lock()
	if s.cachedI18n != nil && s.cachedI18nLang == s.clientLang {
		i := s.cachedI18n
		s.Unlock()
		return i
	}
	lang := s.clientLang
	s.Unlock()
	// Resolve lang (falls back to server default when empty).
	effectiveLang := lang
	if effectiveLang == "" {
		effectiveLang = s.server.erupeConfig.Language
	}
	resolved := getLangStringsFor(effectiveLang)
	s.Lock()
	// Someone may have raced us — overwrite defensively, pointer value is
	// still the one we just built so callers get a consistent view.
	s.cachedI18n = &resolved
	s.cachedI18nLang = lang
	s.Unlock()
	return &resolved
}

// Start starts the session packet send and recv loop(s).
func (s *Session) Start() {
	s.logger.Debug("New connection", zap.String("RemoteAddr", s.rawConn.RemoteAddr().String()))
	// Unlike the sign and entrance server,
	// the client DOES NOT initalize the channel connection with 8 NULL bytes.
	go s.sendLoop()
	go s.recvLoop()
}

// QueueSend queues a packet (raw []byte) to be sent.
func (s *Session) QueueSend(data []byte) {
	if s.closed.Load() {
		return
	}
	if len(data) >= 2 {
		s.logMessage(binary.BigEndian.Uint16(data[0:2]), data, "Server", s.Name)
	}
	select {
	case s.sendPackets <- packet{data: data, nonBlocking: true}:
	case <-s.done:
	}
}

// QueueSendNonBlocking queues a packet (raw []byte) to be sent, dropping the packet entirely if the queue is full.
func (s *Session) QueueSendNonBlocking(data []byte) {
	if s.closed.Load() {
		return
	}
	select {
	case s.sendPackets <- packet{data: data, nonBlocking: true}:
		if len(data) >= 2 {
			s.logMessage(binary.BigEndian.Uint16(data[0:2]), data, "Server", s.Name)
		}
	default:
		s.logger.Warn("Packet queue too full, dropping!")
	}
}

// QueueSendMHF queues a MHFPacket to be sent.
func (s *Session) QueueSendMHF(pkt mhfpacket.MHFPacket) {
	// Make the header
	bf := byteframe.NewByteFrame()
	bf.WriteUint16(uint16(pkt.Opcode()))

	// Build the packet onto the byteframe.
	_ = pkt.Build(bf, s.clientContext)

	// Queue it.
	s.QueueSend(bf.Data())
}

// QueueSendMHFNonBlocking queues a MHFPacket to be sent, dropping the packet entirely if the queue is full.
func (s *Session) QueueSendMHFNonBlocking(pkt mhfpacket.MHFPacket) {
	// Make the header
	bf := byteframe.NewByteFrame()
	bf.WriteUint16(uint16(pkt.Opcode()))

	// Build the packet onto the byteframe.
	_ = pkt.Build(bf, s.clientContext)

	// Queue it.
	s.QueueSendNonBlocking(bf.Data())
}

// QueueAck is a helper function to queue an MSG_SYS_ACK with the given ack handle and data.
func (s *Session) QueueAck(ackHandle uint32, data []byte) {
	bf := byteframe.NewByteFrame()
	bf.WriteUint16(uint16(network.MSG_SYS_ACK))
	bf.WriteUint32(ackHandle)
	bf.WriteBytes(data)
	s.QueueSend(bf.Data())
}

func (s *Session) sendLoop() {
	loopDelay := time.Duration(s.server.erupeConfig.LoopDelay) * time.Millisecond
	if loopDelay < time.Millisecond {
		loopDelay = time.Millisecond
	}
	queued := make([]packet, 0, cap(s.sendPackets))
	for {
		if s.closed.Load() {
			return
		}
		// Leave newly enqueued work for the next iteration.
		count := len(s.sendPackets)
		for range count {
			queued = append(queued, <-s.sendPackets)
		}
		for _, pkt := range queued {
			if pkt.sendContext != nil && pkt.sendContext.Err() != nil {
				if pkt.sent != nil {
					pkt.sent <- pkt.sendContext.Err()
				}
				continue
			}
			if s.rawConn != nil {
				if err := s.rawConn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
					s.logger.Debug("Failed to set channel write deadline", zap.Error(err))
				}
			}
			framed := append(make([]byte, 0, len(pkt.data)+2), pkt.data...)
			framed = append(framed, 0x00, 0x10)
			err := s.cryptConn.SendPacket(framed)
			if pkt.sent != nil {
				pkt.sent <- err
			}
			if err != nil {
				s.logger.Warn("Failed to send packet", zap.Error(err))
				s.markClosed()
				s.closeConnection()
				return
			}
		}
		clear(queued)
		queued = queued[:0]
		time.Sleep(loopDelay)
	}
}

func (s *Session) recvLoop() {
	for {
		if s.closed.Load() {
			// Graceful disconnect - client sent logout packet
			s.logger.Info("Session closed gracefully",
				zap.Uint32("charID", s.charID),
				zap.String("name", s.Name),
				zap.String("disconnect_type", "graceful"),
			)
			logoutPlayer(s)
			return
		}
		if s.rawConn != nil {
			// A zero deadline means "no deadline", which is what SessionReadTimeout returns
			// when the session timeout is disabled for debugging.
			deadline := time.Time{}
			if readTimeout := s.server.erupeConfig.DebugOptions.SessionReadTimeout(); readTimeout > 0 {
				deadline = time.Now().Add(readTimeout)
			}
			if err := s.rawConn.SetReadDeadline(deadline); err != nil {
				s.logger.Debug("Failed to set channel read deadline", zap.Error(err))
			}
		}
		pkt, err := s.cryptConn.ReadPacket()
		if err == io.EOF {
			// Connection lost - client disconnected without logout packet
			sessionDuration := time.Duration(0)
			if s.sessionStart > 0 {
				sessionDuration = time.Since(time.Unix(s.sessionStart, 0))
			}
			s.logger.Info("Connection lost (EOF)",
				zap.Uint32("charID", s.charID),
				zap.String("name", s.Name),
				zap.String("disconnect_type", "connection_lost"),
				zap.Duration("session_duration", sessionDuration),
			)
			logoutPlayer(s)
			return
		} else if err != nil {
			// Connection error - network issue or malformed packet
			s.logger.Warn("Connection error, exiting recv loop",
				zap.Error(err),
				zap.Uint32("charID", s.charID),
				zap.String("name", s.Name),
				zap.String("disconnect_type", "error"),
			)
			logoutPlayer(s)
			return
		}
		s.handlePacketGroup(pkt, 0)
		loopDelay := time.Duration(s.server.erupeConfig.LoopDelay) * time.Millisecond
		if loopDelay < time.Millisecond {
			loopDelay = time.Millisecond
		}
		time.Sleep(loopDelay)
	}
}

const maxPacketGroupDepth = 1024

// handlePacketGroup dispatches every packet concatenated in one decrypted group.
// depth is the position within the group (0 = first packet); packets after the
// first are re-sliced purely by how many bytes the previous packet's Parse()
// consumed, with no length prefix, so an under-reading Parse shifts everything
// after it. The depth threads through so the TraceSaveCorruption logging can
// tell whether a MSG_MHF_SAVEDATA was the sole packet in its group (depth 0,
// cannot be desynced) or batched behind another packet (depth > 0, the only
// situation in which server-side framing could misalign its body).
func (s *Session) handlePacketGroup(pktGroup []byte, depth int) {
	if depth == 0 {
		s.mercenaryCasts.receiving = true
		defer func() {
			s.flushMercenaryCasts()
			s.mercenaryCasts.receiving = false
		}()
	}
	if depth >= maxPacketGroupDepth {
		s.logger.Warn("Packet group exceeds maximum depth",
			zap.Int("depth", depth),
			zap.Int("remainingBytes", len(pktGroup)))
		s.markClosed()
		s.closeConnection()
		return
	}

	s.touchLastPacket()
	bf := byteframe.NewByteFrameFromBytes(pktGroup)
	opcodeUint16 := bf.ReadUint16()
	if len(bf.Data()) >= 6 {
		s.recordAckStart(bf.ReadUint32())
		_, _ = bf.Seek(2, io.SeekStart)
	}
	opcode := network.PacketID(opcodeUint16)

	// This shouldn't be needed, but it's better to recover and let the connection die than to panic the server.
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("Recovered from panic",
				zap.String("name", s.Name),
				zap.Stringer("opcode", opcode),
				zap.Any("panic", r),
				zap.String("stack", string(debug.Stack())),
			)
			s.markClosed()
			s.closeConnection()
		}
	}()

	if opcode != network.MSG_SYS_CAST_BINARY {
		s.flushMercenaryCasts()
	}
	s.logMessage(opcodeUint16, pktGroup, s.Name, "Server")
	s.countSaveActivity(opcode)

	if opcode == network.MSG_SYS_LOGOUT {
		s.markClosed()
		return
	}
	// Get the packet parser and handler for this opcode.
	mhfPkt := mhfpacket.FromOpcode(opcode)
	if mhfPkt == nil {
		s.logger.Warn("Got opcode which we don't know how to parse, can't parse anymore for this group")
		return
	}
	// Parse the packet.
	err := mhfPkt.Parse(bf, s.clientContext)
	if err != nil {
		s.logger.Warn("Packet not implemented",
			zap.String("name", s.Name),
			zap.Stringer("opcode", opcode),
		)
		return
	}
	if bf.Err() != nil {
		s.logger.Warn("Malformed packet (read overflow during parse)",
			zap.String("name", s.Name),
			zap.Stringer("opcode", opcode),
			zap.Error(bf.Err()),
		)
		return
	}
	// Handle the packet.
	handler, ok := s.server.handlerTable[opcode]
	if !ok {
		s.logger.Warn("No handler for opcode", zap.Stringer("opcode", opcode))
		return
	}
	handler(s, mhfPkt)
	// A handler may reject the authenticated operation and terminate the
	// session. Do not dispatch any packets batched behind that rejection.
	if s.closed.Load() {
		return
	}
	// If there is more data on the stream that the .Parse method didn't read, then read another packet off it.
	remainingData := bf.DataFromCurrent()

	// Corruption trace: record how many bytes THIS packet consumed within the
	// group. A savedata packet at depth>0 whose predecessor under-read is the
	// exact mechanism of hypothesis #3 (server framing desync). We only log the
	// interesting cases (batched groups + every savedata) to avoid drowning in
	// per-frame position spam.
	if shouldTracePacketGroupFrame(
		s.server.erupeConfig.DebugOptions.TraceSaveCorruption,
		opcode,
		depth,
		len(remainingData),
	) {
		s.logger.Info("TRACE packet group frame",
			zap.Int("depth", depth),
			zap.Stringer("opcode", opcode),
			zap.Int("group_len", len(pktGroup)),
			zap.Int("consumed_by_this_packet", len(pktGroup)-len(remainingData)),
			zap.Int("remaining_after", len(remainingData)),
			zap.Uint32("charID", s.charID),
		)
	}

	if len(remainingData) >= 2 {
		s.handlePacketGroup(remainingData, depth+1)
	}
}

var ignoredOpcodes = map[network.PacketID]struct{}{
	network.MSG_SYS_END:              {},
	network.MSG_SYS_PING:             {},
	network.MSG_SYS_NOP:              {},
	network.MSG_SYS_TIME:             {},
	network.MSG_SYS_EXTEND_THRESHOLD: {},
	network.MSG_SYS_POSITION_OBJECT:  {},
}

func ignored(opcode network.PacketID) bool {
	_, ok := ignoredOpcodes[opcode]
	return ok
}

func shouldTracePacketGroupFrame(enabled bool, opcode network.PacketID, depth, remainingBytes int) bool {
	return enabled && !ignored(opcode) &&
		(depth > 0 || remainingBytes >= 2 || opcode == network.MSG_MHF_SAVEDATA)
}

func (s *Session) logMessage(opcode uint16, data []byte, sender string, recipient string) {
	if sender == "Server" && !s.server.erupeConfig.DebugOptions.LogOutboundMessages {
		return
	} else if sender != "Server" && !s.server.erupeConfig.DebugOptions.LogInboundMessages {
		return
	}

	opcodePID := network.PacketID(opcode)
	if ignored(opcodePID) {
		return
	}
	var ackHandle uint32
	if len(data) >= 6 {
		ackHandle = binary.BigEndian.Uint32(data[2:6])
	}
	fields := []zap.Field{
		zap.String("sender", sender),
		zap.String("recipient", recipient),
		zap.Uint16("opcode_dec", opcode),
		zap.String("opcode_hex", fmt.Sprintf("0x%04X", opcode)),
		zap.Stringer("opcode_name", opcodePID),
		zap.Int("data_bytes", len(data)),
	}
	if sender == "Server" {
		if t, ok := s.takeAckStart(ackHandle); ok {
			fields = append(fields, zap.Duration("ack_latency", time.Since(t)))
		}
	}
	if s.server.erupeConfig.DebugOptions.LogMessageData {
		if len(data) <= s.server.erupeConfig.DebugOptions.MaxHexdumpLength {
			fields = append(fields, zap.String("data", hex.Dump(data)))
		}
	}
	s.logger.Debug("Packet", fields...)
}

func (s *Session) markClosed() {
	s.closed.Store(true)
	s.integrityMu.Lock()
	release := s.integrityRelease
	s.integrityRelease = nil
	s.integrityMu.Unlock()
	if release != nil {
		release()
	}
	s.dailyCoinsClosedAt.CompareAndSwap(0, time.Now().UnixNano())
	if s.done != nil {
		s.closeOnce.Do(func() {
			close(s.done)
		})
	}
}

func (s *Session) closeConnection() {
	if s.rawConn != nil {
		_ = s.rawConn.Close()
	}
}

func (s *Session) touchLastPacket() {
	s.lastPacketMu.Lock()
	s.lastPacket = time.Now()
	s.lastPacketMu.Unlock()
}

func (s *Session) lastPacketAt() time.Time {
	s.lastPacketMu.RLock()
	last := s.lastPacket
	s.lastPacketMu.RUnlock()
	return last
}

const maxPendingAckTimings = 4096

func (s *Session) recordAckStart(handle uint32) {
	if !s.server.erupeConfig.DebugOptions.LogOutboundMessages {
		return
	}
	now := time.Now()
	s.ackMu.Lock()
	if s.ackStart == nil {
		s.ackStart = make(map[uint32]time.Time)
	}
	if len(s.ackStart) >= maxPendingAckTimings {
		for pendingHandle := range s.ackStart {
			delete(s.ackStart, pendingHandle)
			break
		}
	}
	s.ackStart[handle] = now
	s.ackMu.Unlock()
}

func (s *Session) takeAckStart(handle uint32) (time.Time, bool) {
	s.ackMu.Lock()
	started, ok := s.ackStart[handle]
	if ok {
		delete(s.ackStart, handle)
	}
	s.ackMu.Unlock()
	return started, ok
}

func (s *Session) getObjectId() uint32 {
	s.objectIndex++
	return uint32(s.objectID)<<16 | uint32(s.objectIndex)
}

// Semaphore ID base values
const (
	semaphoreBaseDefault = uint32(0x000F0000)
	semaphoreBaseAlt     = uint32(0x000E0000)
)

// GetSemaphoreID returns the semaphore ID held by the session, varying by semaphore mode.
func (s *Session) GetSemaphoreID() uint32 {
	if s.semaphoreMode {
		return semaphoreBaseAlt + uint32(s.semaphoreID[1])
	} else {
		return semaphoreBaseDefault + uint32(s.semaphoreID[0])
	}
}

func (s *Session) isOp() bool {
	op, err := s.server.userRepo.IsOp(s.userID)
	if err != nil {
		return false
	}
	return op
}
