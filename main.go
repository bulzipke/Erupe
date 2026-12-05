package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"erupe-ce/common/accountprivilege"
	"erupe-ce/common/clientintegrity"
	"erupe-ce/common/gametime"
	"erupe-ce/common/logging"
	"erupe-ce/common/savejournal"
	cfg "erupe-ce/config"
	"erupe-ce/server/api"
	"erupe-ce/server/channelserver"
	"erupe-ce/server/discordbot"
	"erupe-ce/server/entranceserver"
	"erupe-ce/server/migrations"
	"erupe-ce/server/setup"
	"erupe-ce/server/signserver"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"go.uber.org/zap"
)

// Temporary DB auto clean on startup for quick development & testing.
func cleanDB(db *sqlx.DB) {
	_ = db.MustExec("DELETE FROM guild_characters")
	_ = db.MustExec("DELETE FROM guilds")
	_ = db.MustExec("DELETE FROM characters")
	_ = db.MustExec("DELETE FROM users")
}

var Commit = func() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				if len(setting.Value) >= 7 {
					return setting.Value[:7]
				}
				if setting.Value != "" {
					return setting.Value
				}
			}
		}
	}
	return "unknown"
}

func setupDiscordBot(config *cfg.Config, logger *zap.Logger) *discordbot.DiscordBot {
	bot, err := discordbot.NewDiscordBot(discordbot.Options{
		Logger: logger,
		Config: config,
	})

	if err != nil {
		preventClose(config, fmt.Sprintf("Discord: Failed to start, %s", err.Error()))
	}

	// Discord bot
	err = bot.Start()

	if err != nil {
		preventClose(config, fmt.Sprintf("Discord: Failed to start, %s", err.Error()))
	}

	if err = bot.RegisterCommands(); err != nil {
		preventClose(config, fmt.Sprintf("Discord: Failed to start, %s", err.Error()))
	}

	return bot
}

func main() {
	loggingOptions, optionsErr := cfg.LoadLoggingOptions()
	if code, handled, err := logging.Supervise(loggingOptions); handled {
		if err != nil {
			_, _ = fmt.Fprintf(os.Stderr, "Failed to initialize crash logging: %v\n", err)
		}
		os.Exit(code)
	}
	logs, logErr := logging.New(loggingOptions)
	if logErr != nil {
		_, _ = fmt.Fprintf(os.Stderr, "Failed to initialize logging: %v\n", logErr)
		os.Exit(1)
	}
	defer func() { _ = logs.Close() }()
	log.SetOutput(logs.Stdout)
	zapLogger := logs.Logger
	logger := zapLogger.Named("main")
	if optionsErr != nil {
		logger.Fatal("Failed to load logging configuration", zap.Error(optionsErr))
	}

	runSetup := flag.Bool("setup", false, "Launch the setup wizard (even if config.json exists)")
	flag.CommandLine.SetOutput(logs.Stderr)
	flag.Parse()

	var err error

	if *runSetup {
		logger.Info("Launching setup wizard (--setup)")
		if err := setup.Run(logger.Named("setup"), 8080); err != nil {
			logger.Fatal("Setup wizard failed", zap.Error(err))
		}
	}

	config, cfgErr := cfg.LoadConfig()
	if cfgErr != nil {
		if _, err := os.Stat("config.json"); os.IsNotExist(err) {
			logger.Info("No config.json found, launching setup wizard")
			if err := setup.Run(logger.Named("setup"), 8080); err != nil {
				logger.Fatal("Setup wizard failed", zap.Error(err))
			}
			config, cfgErr = cfg.LoadConfig()
			if cfgErr != nil {
				logger.Fatal("Config still invalid after setup", zap.Error(cfgErr))
			}
		} else {
			preventClose(config, fmt.Sprintf("Failed to load config: %s", cfgErr.Error()))
		}
	}

	logger.Info(fmt.Sprintf("Starting Erupe (9.4.1-%s)", Commit()))
	logger.Info(fmt.Sprintf("Client Mode: %s (%d)", config.ClientMode, config.RealClientMode))

	if config.Database.Password == "" {
		preventClose(config, "Database password is blank")
	}

	if net.ParseIP(config.Host) == nil {
		ips, _ := net.LookupIP(config.Host)
		for _, ip := range ips {
			if ip != nil {
				config.Host = ip.String()
				break
			}
		}
		if net.ParseIP(config.Host) == nil {
			preventClose(config, "Invalid host address")
		}
	}

	// Discord bot
	var discordBot *discordbot.DiscordBot = nil

	if config.Discord.Enabled {
		discordBot = setupDiscordBot(config, logger)

		logger.Info("Discord: Started successfully")
	} else {
		logger.Info("Discord: Disabled")
	}

	// Create the postgres DB pool.
	connectString := fmt.Sprintf(
		"host='%s' port='%d' user='%s' password='%s' dbname='%s' sslmode=disable connect_timeout=10",
		config.Database.Host,
		config.Database.Port,
		config.Database.User,
		config.Database.Password,
		config.Database.Database,
	)

	db, err := sqlx.Open("postgres", connectString)
	if err != nil {
		preventClose(config, fmt.Sprintf(
			"Database: Failed to open connection to %s:%d\nError: %s",
			config.Database.Host, config.Database.Port, err.Error(),
		))
	}

	// Test the DB connection.
	pingCtx, pingCancel := context.WithTimeout(context.Background(), 10*time.Second)
	err = db.PingContext(pingCtx)
	pingCancel()
	if err != nil {
		dbAddr := fmt.Sprintf("%s:%d", config.Database.Host, config.Database.Port)
		var hint string
		var pqErr *pq.Error
		var netErr *net.OpError
		switch {
		case errors.As(err, &netErr):
			hint = fmt.Sprintf(
				"Database: PostgreSQL is not reachable at %s\n"+
					"  Check that PostgreSQL is running: systemctl status postgresql (or docker ps)\n"+
					"  Using Docker? Run: cd docker && docker compose up db -d",
				dbAddr,
			)
		case errors.As(err, &pqErr) && pqErr.Code == "28P01":
			hint = fmt.Sprintf(
				"Database: Wrong password for user '%s' at %s\n"+
					"  Update Database.Password in config.json to match your PostgreSQL password.",
				config.Database.User, dbAddr,
			)
		case errors.As(err, &pqErr) && pqErr.Code == "3D000":
			hint = fmt.Sprintf(
				"Database: Database '%s' does not exist on %s\n"+
					"  Create it with: createdb -U %s %s",
				config.Database.Database, dbAddr,
				config.Database.User, config.Database.Database,
			)
		default:
			hint = fmt.Sprintf("Database: Failed to connect to %s — %s", dbAddr, err.Error())
		}
		preventClose(config, hint)
	}

	// Configure connection pool to avoid exhausting PostgreSQL under load.
	db.SetMaxOpenConns(50)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(5 * time.Minute)
	db.SetConnMaxIdleTime(2 * time.Minute)

	logger.Info("Database: Started successfully")

	// Run database migrations
	verBefore, _ := migrations.Version(db)
	applied, migErr := migrations.Migrate(db, logger.Named("migrations"))
	if migErr != nil {
		preventClose(config, fmt.Sprintf("Database migration failed: %s", migErr.Error()))
	}
	if applied > 0 {
		ver, _ := migrations.Version(db)
		logger.Info(fmt.Sprintf("Database: Applied %d migration(s), now at version %d", applied, ver))
	}
	if err := channelserver.BackfillPlaytimeRankings(db, config.RealClientMode, logger.Named("playtime-ranking")); err != nil {
		logger.Warn("Database: playtime ranking backfill failed", zap.Error(err))
	}
	if expiry := config.Sign.SessionTokenExpiry(); expiry > 0 {
		result, err := db.Exec(`DELETE FROM sign_sessions
			WHERE server_id IS NULL
			  AND last_used_at < NOW() - ($1 * INTERVAL '1 second')`, expiry.Seconds())
		if err != nil {
			logger.Warn("Failed to clean expired login sessions", zap.Error(err))
		} else if removed, rowsErr := result.RowsAffected(); rowsErr == nil && removed > 0 {
			logger.Info("Cleaned expired login sessions", zap.Int64("removed", removed))
		}
	}
	if retentionDays := config.SecurityAudit.RetentionDays; retentionDays > 0 {
		result, err := db.Exec(`DELETE FROM security_audit_events
			WHERE created_at < NOW() - ($1 * INTERVAL '1 day')`, retentionDays)
		if err != nil {
			logger.Warn("Failed to clean expired security audit events", zap.Error(err))
		} else if removed, rowsErr := result.RowsAffected(); rowsErr == nil && removed > 0 {
			logger.Info("Cleaned expired security audit events", zap.Int64("removed", removed))
		}
	}

	// Auto-apply seed data on a fresh database so users who skip the wizard
	// still get shops, events, and gacha. Seed files use ON CONFLICT DO NOTHING
	// so this is safe to run even if data already exists.
	if verBefore == 0 && applied > 0 {
		seedApplied, seedErr := migrations.ApplySeedData(db, logger.Named("migrations"))
		if seedErr != nil {
			logger.Warn(fmt.Sprintf("Seed data failed: %s", seedErr.Error()))
		} else if seedApplied > 0 {
			logger.Info(fmt.Sprintf("Database: Applied %d seed data file(s)", seedApplied))
		}
	}

	// Pre-compute all server IDs this instance will own, so we only
	// delete our own rows (safe for multi-instance on the same DB).
	var ownedServerIDs []string
	{
		si := 0
		for _, ee := range config.Entrance.Entries {
			ci := 0
			for range ee.Channels {
				sid := (4096 + si*256) + (16 + ci)
				ownedServerIDs = append(ownedServerIDs, fmt.Sprint(sid))
				ci++
			}
			si++
		}
	}

	// Clear stale data scoped to this instance's server IDs
	if len(ownedServerIDs) > 0 {
		idList := strings.Join(ownedServerIDs, ",")
		if config.DebugOptions.ProxyPort == 0 {
			if _, err := db.Exec("DELETE FROM sign_sessions WHERE server_id IN (" + idList + ")"); err != nil {
				logger.Warn("Failed to clear stale sign sessions", zap.Error(err))
			}
		}
		if _, err := db.Exec("DELETE FROM servers WHERE server_id IN (" + idList + ")"); err != nil {
			logger.Warn("Failed to clear stale server entries", zap.Error(err))
		}
	}
	if _, err := db.Exec(`UPDATE guild_characters SET treasure_hunt=NULL`); err != nil {
		logger.Warn("Failed to reset treasure hunts", zap.Error(err))
	}

	// Clean the DB if the option is on.
	if config.DebugOptions.CleanDB {
		logger.Info("Database: Started clearing...")
		cleanDB(db)
		logger.Info("Database: Finished clearing")
	}

	logger.Info(fmt.Sprintf("Server Time: %s", gametime.Adjusted().String()))

	// Warn if quest files are missing — clients crash without them.
	questPath := filepath.Join(config.BinPath, "quests")
	if entries, err := os.ReadDir(questPath); err != nil || len(entries) == 0 {
		logger.Warn("No quest files found in " + questPath)
		logger.Warn("Download quest/scenario files from: https://files.catbox.moe/xf0l7w.7z")
		logger.Warn("Extract into your BinPath directory (default: bin/)")
		logger.Warn("Without these files, quests will not load and clients will crash.")
	}

	// Validate one shared Collab content cohort before ANY service is exposed.
	// No declaration means no metadata read or change to existing behavior.
	commonCollab, err := channelserver.PrepareCommonCollabRuntimeFromConfig(config, channelserver.NewEventRepository(db))
	if err != nil {
		preventClose(config, fmt.Sprintf("Collab content preparation: %s", err.Error()))
		return
	}

	// Validate immutable allowlist and identity key BEFORE opening any listener.
	var integrity *clientintegrity.Manager
	if config.ClientIntegrity.ResourceKeyFile != "" && !config.ClientIntegrity.Enabled {
		logger.Fatal("Resource key delivery requires ClientIntegrity")
	}
	if config.ClientIntegrity.Enabled {
		if !config.Entrance.Enabled || config.DebugOptions.DisableTokenCheck {
			logger.Fatal("ClientIntegrity requires entrance and authenticated tokens")
		}
		signer, e := accountprivilege.LoadSigner(config.AccountPrivilege.SigningKeyPEM, config.AccountPrivilege.SigningKeyPEMFile, config.AccountPrivilege.SigningKeyID)
		if e != nil {
			logger.Fatal("ClientIntegrity identity key", zap.Error(e))
		}
		integrity, e = clientintegrity.Load(config.ClientIntegrity.ManifestFile, signer, time.Duration(config.ClientIntegrity.IntervalSeconds)*time.Second, time.Duration(config.ClientIntegrity.TimeoutSeconds)*time.Second)
		if e != nil {
			logger.Fatal("ClientIntegrity configuration", zap.Error(e))
		}
		if e = integrity.LoadResourceKey(config.ClientIntegrity.ResourceKeyFile); e != nil {
			logger.Fatal("ClientIntegrity resource key", zap.Error(e))
		}
		defer integrity.Close()
		reloadHook, e := integrity.StartReloadHook(func(added, total int, err error) {
			if err != nil {
				logger.Warn("ClientIntegrity manifest update rejected; retaining accepted builds", zap.Error(err))
				return
			}
			logger.Info("ClientIntegrity manifest accepted", zap.Int("addedBuilds", added), zap.Int("acceptedBuilds", total))
		})
		if e != nil {
			logger.Error("ClientIntegrity reload hook unavailable", zap.Error(e))
		} else {
			defer reloadHook.Close()
		}
	}
	// Open the per-save change journal before any channel can accept a save.
	saveJournal, err := savejournal.Open(config.SaveJournal, config.Logging.Directory)
	if err != nil {
		logger.Fatal("SaveJournal configuration", zap.Error(err))
	}
	defer func() { _ = saveJournal.Close() }()
	if integrity != nil {
		// What clients report about their own PC goes to the server log and
		// the save journal as it arrives, whether or not a save follows.
		integrity.SetEnvironmentSink(channelserver.ClientEnvironmentSink(logger.Named("integrity"), saveJournal))
	}

	// Now start our server(s).

	// Entrance server.

	var entranceServer *entranceserver.Server
	if config.Entrance.Enabled {
		entranceServer = entranceserver.NewServer(
			&entranceserver.Config{
				Integrity:   integrity,
				Logger:      logger.Named("entrance"),
				ErupeConfig: config,
				DB:          db,
			})
		err = entranceServer.Start()
		if err != nil {
			preventClose(config, fmt.Sprintf("Entrance: Failed to start, %s", err.Error()))
		}
		logger.Info("Entrance: Started successfully")
	} else {
		logger.Info("Entrance: Disabled")
	}

	// Sign server.

	var signServer *signserver.Server
	if config.Sign.Enabled {
		signServer = signserver.NewServer(
			&signserver.Config{
				Logger:      logger.Named("sign"),
				ErupeConfig: config,
				DB:          db,
			})
		err = signServer.Start()
		if err != nil {
			preventClose(config, fmt.Sprintf("Sign: Failed to start, %s", err.Error()))
		}
		logger.Info("Sign: Started successfully")
	} else {
		logger.Info("Sign: Disabled")
	}

	// New Sign server
	var ApiServer *api.APIServer
	if config.API.Enabled {
		ApiServer = api.NewAPIServer(
			&api.Config{
				Logger:          logger.Named("sign"),
				AccessLogWriter: logs.Stdout,
				ErupeConfig:     config,
				DB:              db,
			})
		err = ApiServer.Start()
		if err != nil {
			preventClose(config, fmt.Sprintf("API: Failed to start, %s", err.Error()))
		}
		logger.Info("API: Started successfully")
	} else {
		logger.Info("API: Disabled")
	}

	var channels []*channelserver.Server

	if config.Channel.Enabled {
		type pendingChannel struct {
			server      *channelserver.Server
			serverID    int
			worldName   string
			description string
			land        int
			number      int
		}
		var pending []pendingChannel
		si := 0
		ci := 0
		count := 1
		seenPorts := make(map[uint16]string)
		for j, ee := range config.Entrance.Entries {
			var mezFesRotation *channelserver.MezFesRotation
			if ee.Type == 6 && config.GameplayOptions.MezFesRandomMinigame {
				mezFesRotation = channelserver.NewMezFesRotation()
			}
			var collabRotation *channelserver.CollabRotation
			for i, ce := range ee.Channels {
				sid := (4096 + si*256) + (16 + ci)
				if !ce.IsEnabled() {
					logger.Info(fmt.Sprintf("Channel %d (%d): Disabled via config", count, ce.Port))
					ci++
					count++
					continue
				}
				if prev, exists := seenPorts[ce.Port]; exists {
					preventClose(config, fmt.Sprintf("Channel %d: port %d already used by %s", count, ce.Port, prev))
					ci++
					count++
					continue
				}
				seenPorts[ce.Port] = fmt.Sprintf("channel %d", count)
				collabEvent := ce.EffectiveCollabEvent(ee.CollabEvent)
				if collabEvent == "random" && collabRotation == nil {
					// Only random channels share occupancy; fixed/none channels do not
					// hold the draw open when their players are the only ones remaining.
					collabRotation = channelserver.NewCollabRotation()
				}
				c := channelserver.NewServer(&channelserver.Config{
					Integrity:      integrity,
					SaveJournal:    saveJournal,
					ID:             uint16(sid),
					Logger:         logger.Named("channel-" + fmt.Sprint(count)),
					ErupeConfig:    config,
					DB:             db,
					DiscordBot:     discordBot,
					CollabEvent:    collabEvent,
					WorldType:      ee.Type,
					WorldNumber:    j + 1,
					WorldName:      ee.Name,
					ChannelNumber:  i + 1,
					CollabRotation: collabRotation,
					CommonCollab:   commonCollab,
					MezFesRotation: mezFesRotation,
					MezFesMinigame: ce.MezFesMinigame,

					CollabOnlyEventQuests: ee.CollabOnlyEventQuests,
				})
				if ee.IP == "" {
					c.IP = config.Host
				} else {
					c.IP = ee.IP
				}
				c.Port = ce.Port
				c.GlobalID = fmt.Sprintf("%02d%02d", j+1, i+1)
				channels = append(channels, c)
				pending = append(pending, pendingChannel{
					server:      c,
					serverID:    sid,
					worldName:   ee.Name,
					description: ee.Description,
					land:        i + 1,
					number:      count,
				})
				count++
				ci++
			}
			ci = 0
			si++
		}

		// Every channel must see a fully initialized, immutable registry before
		// its accept loop starts. This also avoids copying a Server containing
		// an already-used sync.Map.
		registry := channelserver.NewLocalChannelRegistry(channels)
		for _, c := range channels {
			c.Registry = registry
		}
		if ApiServer != nil {
			ApiServer.SetWorldChatBroadcaster(registry.BroadcastWorldChat)
			ApiServer.SetDeliveryMailNotifier(registry.NotifySystemMailToCharID)
			ApiServer.SetDashboardStageProvider(func() map[uint32]api.DashboardSessionInfo {
				sessions := make(map[uint32]api.DashboardSessionInfo)
				snapshots := registry.SearchSessions(func(channelserver.SessionSnapshot) bool { return true }, 65535)
				for _, snapshot := range snapshots {
					sessions[snapshot.CharID] = api.DashboardSessionInfo{
						StageID:        snapshot.StageID,
						QuestName:      snapshot.QuestName,
						QuestStartedAt: snapshot.QuestStartedAt,
					}
				}
				return sessions
			})
			for _, c := range channels {
				c.SetDashboardChatObserver(ApiServer.RecordGameChat)
			}
		}
		for _, candidate := range pending {
			if err = candidate.server.Start(); err != nil {
				preventClose(config, fmt.Sprintf("Channel: Failed to start, %s", err.Error()))
			}
			if _, err = db.Exec(
				`INSERT INTO servers (server_id, current_players, world_name, world_description, land)
				 VALUES ($1, 0, $2, $3, $4)`,
				candidate.serverID,
				candidate.worldName,
				candidate.description,
				candidate.land,
			); err != nil {
				preventClose(config, fmt.Sprintf("Channel: Failed to register in database, %s", err.Error()))
			}
			logger.Info(fmt.Sprintf("Channel %d (%d): Started successfully", candidate.number, candidate.server.Port))
		}
	}

	logger.Info("Finished starting Erupe")

	// Wait for exit or interrupt with ctrl+C.
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig

	// Phase 1: stop accepting new connections immediately so players seeing
	// the countdown cannot start fresh quests at T-1.
	if config.Channel.Enabled {
		for _, c := range channels {
			c.Shutdown()
		}
	}

	if !config.DisableShutdownCountdown {
		countdown := config.ShutdownCountdownSeconds
		if countdown <= 0 {
			countdown = 10
		}
		for i := 0; i < countdown; i++ {
			message := fmt.Sprintf("Shutting down in %d...", countdown-i)
			for _, c := range channels {
				c.BroadcastShutdownCountdown(countdown - i)
			}
			logger.Info(message)
			select {
			case <-sig:
				logger.Info("Second signal received, forcing shutdown")
				os.Exit(1)
			case <-time.After(time.Second):
			}
		}
	}

	if config.Channel.Enabled {
		// Phase 2: passive drain — give active sessions (mid-quest players)
		// up to ShutdownDrainSeconds to disconnect on their own.
		drainSecs := config.ShutdownDrainSeconds
		if drainSecs < 0 {
			drainSecs = 0
		}
		if drainSecs > 0 {
			passiveCtx, passiveCancel := context.WithTimeout(context.Background(), time.Duration(drainSecs)*time.Second)
			// A second signal cancels the passive drain so the force-close
			// phase runs immediately.
			go func() {
				select {
				case <-sig:
					logger.Info("Second signal received, skipping passive drain")
					passiveCancel()
				case <-passiveCtx.Done():
				}
			}()
			for _, c := range channels {
				c.DrainPassive(passiveCtx)
			}
			passiveCancel()
		}

		// Phase 3: force-close any stragglers so logoutPlayer runs and saves.
		drainCtx, drainCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer drainCancel()
		for _, c := range channels {
			c.ShutdownAndDrain(drainCtx)
		}
	}

	if config.Sign.Enabled {
		signServer.Shutdown()
	}

	if config.API.Enabled {
		ApiServer.Shutdown()
	}

	if config.Entrance.Enabled {
		entranceServer.Shutdown()
	}

	time.Sleep(1 * time.Second)
}

func wait() {
	for {
		time.Sleep(time.Millisecond * 100)
	}
}

func preventClose(config *cfg.Config, text string) {
	log.Printf("Failed to start Erupe: %s", text)
	if config != nil && config.DisableShutdownCountdown {
		os.Exit(0)
	}
	fmt.Println("\nFailed to start Erupe:\n" + text)
	go wait()
	fmt.Println("\nPress Enter/Return to exit...")
	_, _ = fmt.Scanln()
	os.Exit(0)
}
