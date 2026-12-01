package channelserver

import (
	"context"
	"encoding/binary"
	"errors"
	"erupe-ce/common/clientintegrity"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"erupe-ce/common/byteframe"
	"erupe-ce/common/decryption"
	"erupe-ce/common/questdelivery"
	"erupe-ce/common/savejournal"
	"erupe-ce/common/stringsupport"
	cfg "erupe-ce/config"
	"erupe-ce/network"
	"erupe-ce/network/binpacket"
	"erupe-ce/network/mhfpacket"
	"erupe-ce/server/discordbot"
	"erupe-ce/server/securityaudit"

	"github.com/jmoiron/sqlx"
	"go.uber.org/zap"
)

// Config struct allows configuring the server.
type Config struct {
	Integrity      *clientintegrity.Manager
	SaveJournal    *savejournal.Journal // Shared by every channel; nil disables it.
	ID             uint16
	Logger         *zap.Logger
	DB             *sqlx.DB
	DiscordBot     *discordbot.DiscordBot
	ErupeConfig    *cfg.Config
	Name           string
	Enable         bool
	CollabEvent    string
	WorldType      uint8
	WorldNumber    int
	WorldName      string
	ChannelNumber  int
	CollabRotation *CollabRotation
	CommonCollab   *CommonCollabRuntimeCohort // Shared startup-only content plan, not player authority.
	MezFesRotation *MezFesRotation
	MezFesMinigame uint16

	CollabOnlyEventQuests bool
}

// Server is a MHF channel server.
//
// Lock ordering (acquire in this order to avoid deadlocks):
//  1. Server.Mutex          – protects sessions map
//  2. Stage.RWMutex         – protects per-stage state (clients, objects)
//  3. Server.semaphoreLock  – protects semaphore map
//
// Note: Server.stages is a StageMap (sync.Map-backed), so it requires no
// external lock for reads or writes.
//
// Raviente lifecycle transitions use their own strict order:
//
//	Server.ravienteLifecycleMu -> Server.semaphoreLock -> Raviente.Mutex
//
// Repository calls retain only ravienteLifecycleMu; gameplay locks are always
// released before waiting for PostgreSQL.
//
// Self-contained stores (userBinary, minidata, questCache) manage their
// own locks internally and may be acquired at any point.
type Server struct {
	integrity   *clientintegrity.Manager
	saveJournal *savejournal.Journal
	sync.Mutex
	Registry           ChannelRegistry
	ID                 uint16
	GlobalID           string
	IP                 string
	Port               uint16
	logger             *zap.Logger
	db                 *sqlx.DB
	charRepo           CharacterRepo
	guildRepo          GuildRepo
	userRepo           UserRepo
	gachaRepo          GachaRepo
	houseRepo          HouseRepo
	festaRepo          FestaRepo
	towerRepo          TowerRepo
	rengokuRepo        RengokuRepo
	mailRepo           MailRepo
	stampRepo          StampRepo
	distRepo           DistributionRepo
	sessionRepo        SessionRepo
	eventRepo          EventRepo
	achievementRepo    AchievementRepo
	shopRepo           ShopRepo
	cafeRepo           CafeRepo
	goocooRepo         GoocooRepo
	divaRepo           DivaRepo
	miscRepo           MiscRepo
	scenarioRepo       ScenarioRepo
	mercenaryRepo      MercenaryRepo
	tournamentRepo     TournamentRepo
	caravanRepo        CaravanRepo
	palloneRepo        PalloneRepo
	palloneService     *PalloneService
	mailService        *MailService
	guildService       *GuildService
	achievementService *AchievementService
	gachaService       *GachaService
	towerService       *TowerService
	festaService       *FestaService
	erupeConfig        *cfg.Config
	collabEvent        string
	collabOnlyEvents   bool
	excludeCollab      bool
	worldType          uint8
	worldNumber        int
	worldName          string
	channelNumber      int
	questDelivery      *questdelivery.Catalog
	commonPublication  *questdelivery.CommonPublicationCohort
	questLicenses      *QuestLicenseService
	questLicenseShop   *QuestLicenseShop
	questAccess        *QuestAccessGameplay
	collabRotation     *CollabRotation
	commonCollab       *CommonCollabRuntimeCohort
	questDeliveryClock func() time.Time // Private test seam; nil uses the server wall clock, never client input.
	mezFesRotation     *MezFesRotation
	mezFesMinigame     uint16
	presence           channelPresence
	acceptConns        chan net.Conn
	deleteConns        chan net.Conn
	sessions           map[net.Conn]*Session
	listener           net.Listener // Listener that is created when Server.Start is called.
	isShuttingDown     bool
	done               chan struct{} // Closed on Shutdown to wake background goroutines.

	stages StageMap

	// Used to map different languages
	i18n i18n

	userBinary *UserBinaryStore
	minidata   *MinidataStore

	// Per-character save locks prevent concurrent save operations for the
	// same character from racing and defeating corruption detection.
	charSaveLocks CharacterLocks

	// Semaphore
	semaphoreLock  sync.RWMutex
	semaphore      map[string]*Semaphore
	semaphoreIndex uint32

	// Discord chat integration
	discordBot *discordbot.DiscordBot

	// Optional read-only observer used by the local HTTP dashboard.
	dashboardChatObserver func(scope, sender, message string)

	name string

	// Serializes Raviente generation start/completion/reset transitions across
	// register handlers, commands, auto-start, and semaphore teardown.  Gameplay
	// locks are acquired only after this mutex and released before repository I/O.
	ravienteLifecycleMu sync.Mutex
	raviente            *Raviente

	questCache *QuestCache

	rengokuBin []byte // Cached rengoku_data.bin (ECD-encrypted, served to clients as-is)

	handlerTable map[network.PacketID]handlerFunc

	guildMissionRepo     GuildMissionRepo
	guildMissionService  *GuildMissionService
	huntRecordRepo       HuntRecordRepo
	weaponUsageRepo      WeaponUsageRepo
	legendQuestUsageRepo LegendQuestUsageRepo
	mezFesPlayRepo       MezFesPlayRepo
	ravienteRunRepo      RavienteRunRepo
	ravienteRunTracker   *RavienteRunTracker
	questStatsRepo       QuestStatsRepo
	securityAuditRepo    *securityaudit.Repository

	// Immutable server-authoritative filter loaded from Config.NGWordsFile.
	ngWordFilter  *stringsupport.NGWordFilter
	ngWordLoadErr error
}

// configureChannelContent runs once before accepting players. Keep content
// selection independent of database initialization so its inheritance is testable.
func (s *Server) configureChannelContent(config *Config) {
	s.worldType, s.collabEvent = config.WorldType, config.CollabEvent
	s.collabOnlyEvents = config.CollabOnlyEventQuests
	s.excludeCollab = !s.collabOnlyEvents && config.ErupeConfig != nil && config.ErupeConfig.Entrance.HasCollabOnlyQuestWorld()
	s.worldNumber = config.WorldNumber
	s.worldName, s.channelNumber = config.WorldName, config.ChannelNumber
	if config.ErupeConfig != nil {
		s.questDelivery = config.ErupeConfig.QuestDeliveryCatalog
		s.commonPublication = config.ErupeConfig.QuestDeliveryPublication
	}
	s.collabRotation = config.CollabRotation
	s.commonCollab = config.CommonCollab
	if config.CollabEvent == collabRandom && s.collabRotation == nil {
		s.collabRotation = NewCollabRotation()
	}
	s.mezFesMinigame, s.mezFesRotation = config.MezFesMinigame, config.MezFesRotation
	if config.MezFesMinigame != 0 {
		s.mezFesRotation = nil
	} else if config.WorldType == 6 && config.ErupeConfig.GameplayOptions.MezFesRandomMinigame && s.mezFesRotation == nil {
		s.mezFesRotation = NewMezFesRotation()
	}
}

// NewServer creates a new Server type.
func NewServer(config *Config) *Server {
	s := &Server{
		integrity:      config.Integrity,
		saveJournal:    config.SaveJournal,
		ID:             config.ID,
		logger:         config.Logger,
		db:             config.DB,
		erupeConfig:    config.ErupeConfig,
		acceptConns:    make(chan net.Conn),
		deleteConns:    make(chan net.Conn),
		done:           make(chan struct{}),
		sessions:       make(map[net.Conn]*Session),
		userBinary:     NewUserBinaryStore(),
		minidata:       NewMinidataStore(),
		semaphore:      make(map[string]*Semaphore),
		semaphoreIndex: 7,
		discordBot:     config.DiscordBot,
		name:           config.Name,
		raviente: &Raviente{
			id:       1,
			register: make([]uint32, 30),
			state:    make([]uint32, 30),
			support:  make([]uint32, 30),
		},
		questCache:   NewQuestCache(config.ErupeConfig.QuestCacheExpiry),
		handlerTable: buildHandlerTable(),
	}
	s.configureChannelContent(config)
	if config.ErupeConfig.NGWordsFile != "" {
		words, err := stringsupport.LoadNGWordsCSV(config.ErupeConfig.NGWordsFile)
		if err != nil {
			s.ngWordLoadErr = err
			config.Logger.Error("NG-word CSV could not be loaded",
				zap.String("path", config.ErupeConfig.NGWordsFile), zap.Error(err))
		} else {
			s.ngWordFilter = stringsupport.NewNGWordFilter(words)
			config.Logger.Info("Loaded server-side NG-word filter",
				zap.String("path", config.ErupeConfig.NGWordsFile), zap.Int("words", s.ngWordFilter.WordCount()))
		}
	}

	s.charRepo = NewCharacterRepository(config.DB)
	s.guildRepo = NewGuildRepository(config.DB)
	s.guildMissionRepo = NewGuildMissionRepository(config.DB)
	s.huntRecordRepo = NewHuntRecordRepository(config.DB)
	s.weaponUsageRepo = NewWeaponUsageRepository(config.DB)
	s.legendQuestUsageRepo = NewLegendQuestUsageRepository(config.DB)
	if config.DB != nil {
		s.mezFesPlayRepo = NewMezFesPlayRepository(config.DB)
		s.ravienteRunRepo = NewRavienteRunRepository(config.DB)
		s.ravienteRunTracker = NewRavienteRunTracker(s.ravienteRunRepo, config.Logger)
	}
	s.questStatsRepo = NewQuestStatsRepository(config.DB)
	s.securityAuditRepo = securityaudit.NewRepository(config.DB)
	s.userRepo = NewUserRepository(config.DB)
	s.gachaRepo = NewGachaRepository(config.DB, s.logger)
	s.houseRepo = NewHouseRepository(config.DB)
	s.festaRepo = NewFestaRepository(config.DB)
	s.towerRepo = NewTowerRepository(config.DB)
	s.rengokuRepo = NewRengokuRepository(config.DB)
	s.mailRepo = NewMailRepository(config.DB)
	s.stampRepo = NewStampRepository(config.DB)
	s.distRepo = NewDistributionRepository(config.DB)
	s.sessionRepo = NewSessionRepository(config.DB, config.ErupeConfig.Sign.SessionTokenExpiry())
	s.eventRepo = NewEventRepository(config.DB)
	s.achievementRepo = NewAchievementRepository(config.DB)
	s.shopRepo = NewShopRepository(config.DB)
	s.cafeRepo = NewCafeRepository(config.DB)
	s.goocooRepo = NewGoocooRepository(config.DB)
	divaRepo := NewDivaRepository(config.DB)
	if err := divaRepo.ConfigureDivaMapSpecialTreasures(config.ErupeConfig.GameplayOptions.DivaMapRedTreasureMode, time.Time{}); err != nil {
		s.logger.Warn("Diva special treasure policy unavailable; retaining ordinary map presentation", zap.Error(err))
	}
	s.divaRepo = divaRepo
	s.miscRepo = NewMiscRepository(config.DB)
	s.scenarioRepo = NewScenarioRepository(config.DB)
	s.mercenaryRepo = NewMercenaryRepository(config.DB)
	s.tournamentRepo = NewTournamentRepository(config.DB)
	s.caravanRepo = NewCaravanRepository(config.DB)
	s.palloneRepo = NewPalloneRepository(config.DB)
	s.palloneService = NewPalloneService(s.palloneRepo)

	s.mailService = NewMailService(s.mailRepo, s.guildRepo, s.logger)
	s.guildService = NewGuildService(s.guildRepo, s.mailService, s.charRepo, s.logger, s.characterI18n)
	s.guildMissionService = NewGuildMissionService(s.guildMissionRepo, s.logger)
	s.achievementService = NewAchievementService(s.achievementRepo, s.logger)
	s.gachaService = NewGachaService(s.gachaRepo, s.userRepo, s.charRepo, s.logger)
	s.towerService = NewTowerService(s.towerRepo, s.logger)
	s.festaService = NewFestaService(s.festaRepo, s.logger)

	// Mezeporta
	s.stages.Store("sl1Ns200p0a0u0", NewStage("sl1Ns200p0a0u0"))

	// Rasta bar stage
	s.stages.Store("sl1Ns211p0a0u0", NewStage("sl1Ns211p0a0u0"))

	// Pallone Carvan
	s.stages.Store("sl1Ns260p0a0u0", NewStage("sl1Ns260p0a0u0"))

	// Pallone Guest House 1st Floor
	s.stages.Store("sl1Ns262p0a0u0", NewStage("sl1Ns262p0a0u0"))

	// Pallone Guest House 2nd Floor
	s.stages.Store("sl1Ns263p0a0u0", NewStage("sl1Ns263p0a0u0"))

	// Diva fountain / prayer fountain.
	s.stages.Store("sl2Ns379p0a0u0", NewStage("sl2Ns379p0a0u0"))

	// MezFes
	s.stages.Store("sl1Ns462p0a0u0", NewStage("sl1Ns462p0a0u0"))

	s.rengokuBin = loadRengokuBinary(config.ErupeConfig.BinPath, s.logger)

	s.i18n = getLangStrings(s)

	return s
}

// Start starts the server in a new goroutine.
func (s *Server) Start() error {
	if s.erupeConfig.ClientIntegrity.Enabled && (s.integrity == nil || s.erupeConfig.DebugOptions.DisableTokenCheck) {
		return fmt.Errorf("client integrity runtime/authentication missing")
	}
	if err := s.validateCommonPublicationBinding(); err != nil {
		return err
	}
	if err := s.validateCommonCollabRuntime(); err != nil {
		return err
	}
	if s.erupeConfig.QuestDelivery.Enabled && s.questDelivery == nil {
		return fmt.Errorf("quest delivery is enabled without a validated manifest")
	}
	if s.erupeConfig.QuestLicenses.Enabled && (s.erupeConfig.QuestLicenseCatalog == nil || s.erupeConfig.QuestLicenseDisplay == nil) {
		return fmt.Errorf("quest licenses are enabled without validated catalog and display documents")
	}
	if s.ngWordLoadErr != nil {
		return fmt.Errorf("load NG-word CSV %q: %w", s.erupeConfig.NGWordsFile, s.ngWordLoadErr)
	}
	l, err := net.Listen("tcp", fmt.Sprintf(":%d", s.Port))
	if err != nil {
		return err
	}
	s.listener = l
	if s.erupeConfig.QuestLicenses.Enabled {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err = s.initializeQuestLicenses(ctx)
		cancel()
		if err != nil {
			_ = l.Close()
			return fmt.Errorf("initialize quest licenses: %w", err)
		}
	}
	if repo, ok := s.sessionRepo.(*SessionRepository); ok && s.db != nil && s.erupeConfig.DebugOptions.ProxyPort == 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err = repo.RecoverDashboardCoinSessions(ctx, s.ID)
		cancel()
		if err != nil {
			_ = l.Close()
			return fmt.Errorf("recover dashboard coin queue: %w", err)
		}
	}
	if s.erupeConfig.TowerRotation.Enabled {
		if _, err := s.towerEvent(TimeAdjusted()); err != nil {
			_ = l.Close()
			return fmt.Errorf("initialize Tower rotation: %w", err)
		}
	}
	if err := s.initializeDivaRotation(); err != nil {
		_ = l.Close()
		return fmt.Errorf("initialize Diva rotation: %w", err)
	}
	if err := s.initializeFestaRotation(); err != nil {
		_ = l.Close()
		return fmt.Errorf("initialize Festa rotation: %w", err)
	}

	// Claim the TCP endpoint before recovering DB lifecycle state.  Otherwise a
	// duplicate process that cannot bind this channel could abort the live
	// process's active Raviente run before Start returns its bind error.
	if s.ravienteRunTracker != nil {
		if err := s.ravienteRunTracker.Initialize(s.ravienteRunChannelKey(), time.Now()); err != nil {
			s.logger.Error("Failed to abort stale Raviente run records", zap.Error(err))
		}
	}

	initCommands(s.erupeConfig.Commands, s.logger)

	go s.acceptClients()
	go s.manageSessions()
	if s.db != nil && s.erupeConfig.RealClientMode == cfg.ZZ {
		go s.runMezSettlements()
	}
	go s.invalidateSessions()
	go s.raviAutoStart()   // no-op unless GameplayOptions.RaviAutoStartSeconds > 0
	go s.raviAutoSupport() // no-op unless a Raviente auto-support interval is enabled
	go s.settleDivaMaps()
	go s.rotateTowerEvents()
	go s.rotatePalloneEvents()
	go s.rotateDivaEvents()
	go s.rotateFestaEvents()
	go s.rotateInactiveGuildLeaders()

	// Start the discord bot for chat integration.
	if s.erupeConfig.Discord.Enabled && s.discordBot != nil {
		s.discordBot.AddHandler(s.onDiscordMessage)
		s.discordBot.AddHandler(s.onInteraction)
	}

	return nil
}

// Shutdown tries to shut down the server gracefully. Safe to call multiple times.
func (s *Server) Shutdown() {
	s.Lock()
	alreadyShutDown := s.isShuttingDown
	s.isShuttingDown = true
	s.Unlock()

	if alreadyShutDown {
		return
	}

	close(s.done)

	if s.listener != nil {
		_ = s.listener.Close()
	}

}

// DrainPassive waits for active sessions to disconnect naturally (e.g. players
// finishing a quest and logging out) without force-closing anything. Returns
// when the session count reaches zero or ctx is cancelled. Callers should have
// already invoked Shutdown() to close the listener so no new sessions arrive.
func (s *Server) DrainPassive(ctx context.Context) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		s.Lock()
		n := len(s.sessions)
		s.Unlock()
		if n == 0 {
			s.logger.Info("Passive drain complete: all sessions disconnected")
			return
		}
		select {
		case <-ctx.Done():
			s.logger.Info("Passive drain deadline reached", zap.Int("remaining_sessions", n))
			return
		case <-ticker.C:
		}
	}
}

// ShutdownAndDrain stops accepting new connections, force-closes every active
// session so that their logoutPlayer cleanup runs (saves character data, removes
// from stages, etc.), then waits until all sessions have been removed from the
// sessions map or ctx is cancelled.  It is safe to call multiple times.
func (s *Server) ShutdownAndDrain(ctx context.Context) {
	s.Shutdown()

	// Snapshot all active connections while holding the lock, then close them
	// outside the lock so we don't hold it during I/O.  Closing a connection
	// causes the session's recvLoop to see io.EOF and call logoutPlayer(), which
	// in turn deletes the entry from s.sessions under the server mutex.
	s.Lock()
	conns := make([]net.Conn, 0, len(s.sessions))
	for conn := range s.sessions {
		conns = append(conns, conn)
	}
	s.Unlock()

	for _, conn := range conns {
		_ = conn.Close()
	}

	// Poll until logoutPlayer has removed every session or the deadline passes.
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			s.Lock()
			remaining := len(s.sessions)
			s.Unlock()
			s.logger.Warn("Shutdown drain timed out", zap.Int("remaining_sessions", remaining))
			return
		case <-ticker.C:
			s.Lock()
			n := len(s.sessions)
			s.Unlock()
			if n == 0 {
				s.logger.Info("Shutdown drain complete")
				return
			}
		}
	}
}

func (s *Server) acceptClients() {
	var retryDelay time.Duration
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			s.Lock()
			shutdown := s.isShuttingDown
			s.Unlock()

			if shutdown || errors.Is(err, net.ErrClosed) {
				break
			} else {
				s.logger.Warn("Error accepting client", zap.Error(err))
				if retryDelay == 0 {
					retryDelay = 5 * time.Millisecond
				} else {
					retryDelay *= 2
					if retryDelay > time.Second {
						retryDelay = time.Second
					}
				}
				time.Sleep(retryDelay)
				continue
			}
		}
		retryDelay = 0
		select {
		case s.acceptConns <- conn:
		case <-s.done:
			_ = conn.Close()
			return
		}
	}
}

func (s *Server) manageSessions() {
	for {
		select {
		case <-s.done:
			return
		case newConn := <-s.acceptConns:
			session := NewSession(s, newConn)

			s.Lock()
			s.sessions[newConn] = session
			s.Unlock()

			session.Start()

		case delConn := <-s.deleteConns:
			s.Lock()
			delete(s.sessions, delConn)
			s.Unlock()
		}
	}
}

func (s *Server) getObjectId() uint16 {
	s.Lock()
	defer s.Unlock()
	ids := make(map[uint16]struct{})
	for _, sess := range s.sessions {
		ids[sess.objectID] = struct{}{}
	}
	for i := uint16(1); i < 100; i++ {
		if _, ok := ids[i]; !ok {
			return i
		}
	}
	s.logger.Warn("object ids overflowed", zap.Int("sessions", len(s.sessions)))
	return 0
}

func (s *Server) sessionCount() int {
	s.Lock()
	count := len(s.sessions)
	s.Unlock()
	return count
}

func (s *Server) sessionSnapshot() []*Session {
	s.Lock()
	sessions := make([]*Session, 0, len(s.sessions))
	for _, session := range s.sessions {
		sessions = append(sessions, session)
	}
	s.Unlock()
	return sessions
}

// sessionCheckInterval is how often invalidateSessions scans for stalled sessions. It is
// capped at the timeout itself so short timeouts are not rounded up by the scan period.
const sessionCheckInterval = 10 * time.Second

func (s *Server) invalidateSessions() {
	timeout := s.erupeConfig.DebugOptions.SessionTimeout()
	if timeout == 0 {
		s.logger.Warn("Session timeout disabled (DebugOptions.SessionTimeoutSeconds=0); " +
			"stalled sessions will not be disconnected")
		return
	}

	interval := sessionCheckInterval
	if timeout < interval {
		interval = timeout
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-ticker.C:
		}

		s.Lock()
		var timedOut []*Session
		for _, sess := range s.sessions {
			if time.Since(sess.lastPacketAt()) > timeout {
				timedOut = append(timedOut, sess)
			}
		}
		s.Unlock()

		for _, sess := range timedOut {
			s.logger.Info("session timeout",
				zap.String("Name", sess.Name),
				zap.Duration("timeout", timeout),
			)
			logoutPlayer(sess)
		}
	}
}

// BroadcastMHF queues a MHFPacket to be sent to all sessions.
func (s *Server) BroadcastMHF(pkt mhfpacket.MHFPacket, ignoredSession *Session) {
	for _, session := range s.sessionSnapshot() {
		if session == ignoredSession {
			continue
		}

		// Make the header
		bf := byteframe.NewByteFrame()
		bf.WriteUint16(uint16(pkt.Opcode()))

		// Build the packet onto the byteframe.
		_ = pkt.Build(bf, session.clientContext)

		// Enqueue in a non-blocking way that drops the packet if the connections send buffer channel is full.
		session.QueueSendNonBlocking(bf.Data())
	}
}

// WorldcastMHF broadcasts a packet to all sessions across all channel servers.
func (s *Server) WorldcastMHF(pkt mhfpacket.MHFPacket, ignoredSession *Session, ignoredChannel *Server) {
	s.Registry.Worldcast(pkt, ignoredSession, ignoredChannel)
}

// BroadcastShutdownCountdown sends each session a notice in its preferred language.
func (s *Server) BroadcastShutdownCountdown(seconds int) {
	for _, session := range s.sessionSnapshot() {
		sendServerChatMessage(session, fmt.Sprintf(session.I18n().shutdown, seconds))
	}
}

// BroadcastChatMessage broadcasts a simple chat message to all the sessions.
func (s *Server) BroadcastChatMessage(message string) {
	bf := byteframe.NewByteFrame()
	bf.SetLE()
	msgBinChat := &binpacket.MsgBinChat{
		Unk0:       0,
		Type:       5,
		Flags:      chatFlagServer,
		Message:    message,
		SenderName: s.name,
	}
	_ = msgBinChat.Build(bf)

	s.BroadcastMHF(&mhfpacket.MsgSysCastedBinary{
		MessageType:    BinaryMessageTypeChat,
		RawDataPayload: bf.Data(),
	}, nil)
}

// DiscordChannelSend sends a chat message to the configured Discord channel.
func (s *Server) DiscordChannelSend(charName string, content string) {
	if s.erupeConfig.Discord.Enabled && s.discordBot != nil {
		message := fmt.Sprintf("**%s**: %s", charName, content)
		_ = s.discordBot.RealtimeChannelSend(message)
	}
}

// SetDashboardChatObserver registers a callback for player-originated chat
// that is safe to expose on the dashboard. It must be called before the
// channel accept loop starts.
func (s *Server) SetDashboardChatObserver(observer func(scope, sender, message string)) {
	s.dashboardChatObserver = observer
}

func (s *Server) observeDashboardChat(scope, sender, message string) {
	if s.dashboardChatObserver != nil {
		s.dashboardChatObserver(scope, sender, message)
	}
}

// DiscordScreenShotSend sends a screenshot link to the configured Discord channel.
func (s *Server) DiscordScreenShotSend(charName string, title string, description string, articleToken string) {
	if s.erupeConfig.Discord.Enabled && s.discordBot != nil {
		imageUrl := fmt.Sprintf("%s:%d/api/ss/bbs/%s", s.erupeConfig.Screenshots.Host, s.erupeConfig.Screenshots.Port, articleToken)
		message := fmt.Sprintf("**%s**: %s - %s %s", charName, title, description, imageUrl)
		_ = s.discordBot.RealtimeChannelSend(message)
	}
}

// FindSessionByCharID looks up a session by character ID across all channels.
func (s *Server) FindSessionByCharID(charID uint32) *Session {
	return s.Registry.FindSessionByCharID(charID)
}

// FindOtherCharacterSession reports whether another character on the same account
// is already connected, returning its name.
func (s *Server) FindOtherCharacterSession(userID, charID uint32) (string, bool) {
	return s.Registry.FindOtherCharacterSession(userID, charID)
}

// DisconnectUser disconnects all sessions belonging to the given user ID.
func (s *Server) DisconnectUser(uid uint32) {
	cids, err := s.charRepo.GetCharIDsByUserID(uid)
	if err != nil {
		s.logger.Error("Failed to query characters for disconnect", zap.Error(err))
	}
	s.Registry.DisconnectUser(cids)
}

// FindObjectByChar finds a stage object owned by the given character ID.
func (s *Server) FindObjectByChar(charID uint32) *Object {
	var found *Object
	s.stages.Range(func(_ string, stage *Stage) bool {
		stage.RLock()
		for _, obj := range stage.objects {
			if obj.ownerCharID == charID {
				found = obj
				stage.RUnlock()
				return false // stop iteration
			}
		}
		stage.RUnlock()
		return true
	})
	return found
}

// HasSemaphore checks if the given session is hosting any semaphore.
func (s *Server) HasSemaphore(ses *Session) bool {
	s.semaphoreLock.RLock()
	defer s.semaphoreLock.RUnlock()
	for _, semaphore := range s.semaphore {
		semaphore.RLock()
		isHost := semaphore.host == ses
		semaphore.RUnlock()
		if isHost {
			return true
		}
	}
	return false
}

// semaphoreMembershipsLocked counts registry entries containing ses. The
// caller must hold semaphoreLock.
func (s *Server) semaphoreMembershipsLocked(ses *Session) int {
	count := 0
	for _, semaphore := range s.semaphore {
		semaphore.RLock()
		_, member := semaphore.clients[ses]
		semaphore.RUnlock()
		if member {
			count++
		}
	}
	return count
}

// Server ID arithmetic constants
const (
	serverIDHighMask = uint16(0xFF00)
	serverIDBase     = 0x1000 // first server ID offset
	serverIDStride   = 0x100  // spacing between server IDs
)

// Season returns the current in-game season (0-2) based on server ID and time.
func (s *Server) Season() uint8 {
	sid := int64(((s.ID & serverIDHighMask) - serverIDBase) / serverIDStride)
	return uint8(((TimeAdjusted().Unix() / secsPerDay) + sid) % 3)
}

// loadRengokuBinary loads and caches Hunting Road config. It tries
// rengoku_data.bin first and falls back to rengoku_data.json (built on the
// fly). Returns ECD-encrypted bytes ready to serve, or nil if no valid source
// is found.
func loadRengokuBinary(binPath string, logger *zap.Logger) []byte {
	path := filepath.Join(binPath, "rengoku_data.bin")
	data, err := os.ReadFile(path)
	if err == nil {
		if len(data) < 4 {
			logger.Warn("rengoku_data.bin too small, ignoring",
				zap.Int("bytes", len(data)))
		} else if magic := binary.LittleEndian.Uint32(data[:4]); magic != decryption.ECDMagic {
			logger.Warn("rengoku_data.bin has invalid ECD magic, ignoring",
				zap.String("expected", fmt.Sprintf("0x%08x", decryption.ECDMagic)),
				zap.String("got", fmt.Sprintf("0x%08x", magic)))
		} else {
			// Decrypt and decompress to validate the internal structure and emit a
			// human-readable summary at startup. Failures here are non-fatal: the
			// encrypted blob is still served to clients unchanged.
			if plain, decErr := decryption.DecodeECD(data); decErr != nil {
				logger.Warn("rengoku_data.bin ECD decryption failed — serving anyway",
					zap.Error(decErr))
			} else {
				raw := decryption.UnpackSimple(plain)
				if info, parseErr := parseRengokuBinary(raw); parseErr != nil {
					logger.Warn("rengoku_data.bin structural validation failed",
						zap.Error(parseErr))
				} else {
					logger.Info("Hunting Road config",
						zap.Int("multi_floors", info.MultiFloors),
						zap.Int("multi_spawn_tables", info.MultiSpawnTables),
						zap.Int("solo_floors", info.SoloFloors),
						zap.Int("solo_spawn_tables", info.SoloSpawnTables),
						zap.Int("unique_monsters", info.UniqueMonsters),
					)
				}
			}
			logger.Info("Loaded rengoku_data.bin", zap.Int("bytes", len(data)))
			return data
		}
	}

	if enc := loadRengokuFromJSON(binPath, logger); enc != nil {
		return enc
	}

	logger.Warn("No Hunting Road config found (rengoku_data.bin or rengoku_data.json), Hunting Road will be unavailable")
	return nil
}
