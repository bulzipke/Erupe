package channelserver

import (
	"context"
	"time"

	"erupe-ce/common/clientintegrity"
	"erupe-ce/common/savejournal"

	"go.uber.org/zap"
)

func (s *Session) attachClientIntegrity(tid, cid uint32, token string) bool {
	if !s.server.erupeConfig.ClientIntegrity.Enabled {
		return true
	}
	closeChannel := func() {
		s.markClosed()
		s.closeConnection()
	}
	m := s.server.integrity
	if m == nil || s.server.erupeConfig.DebugOptions.DisableTokenCheck {
		s.logger.Warn("Disconnecting channel: client integrity is not available", zap.Uint32("charID", cid))
		closeChannel()
		return false
	}
	s.integrityMu.Lock()
	already := s.integrityRelease != nil
	s.integrityMu.Unlock()
	if already {
		s.logger.Warn("Disconnecting channel: second integrity binding on one connection", zap.Uint32("charID", cid))
		closeChannel()
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), m.Timeout())
	defer cancel()
	release, err := m.Attach(ctx, clientintegrity.SessionKey(tid, cid, token), func(reason error) {
		s.logIntegrityEnd(cid, reason)
		closeChannel()
	})
	if err != nil {
		s.logger.Warn("Disconnecting channel: no fresh client integrity proof", zap.Uint32("charID", cid), zap.Error(err))
		closeChannel()
		return false
	}
	s.integrityMu.Lock()
	if s.closed.Load() {
		s.integrityMu.Unlock()
		release()
		return false
	}
	s.integrityRelease = release
	s.integrityMu.Unlock()
	return true
}

// logIntegrityEnd says why the integrity connection behind this channel ended.
// A failed check is a warning; the game simply going away (exit, crash,
// network drop) is not.
func (s *Session) logIntegrityEnd(cid uint32, reason error) {
	kind := clientintegrity.ReasonOf(reason)
	fields := []zap.Field{zap.Uint32("charID", cid), zap.String("reason", kind), zap.Error(reason)}
	switch kind {
	case clientintegrity.ReasonRejected, clientintegrity.ReasonTimeout:
		s.logger.Warn("Disconnecting channel: client integrity check failed", fields...)
	default:
		s.logger.Info("Disconnecting channel: client integrity connection ended", fields...)
	}
}

// ClientEnvironmentSink records the environment reports the integrity manager
// passes on (the first of each game run, then changes): a server log line,
// a warning when a known memory editor or a debugger was seen, and an "env"
// line in the save journal, which is kept far longer than the server log.
//
// This is evidence for later review. Nothing is blocked or disconnected here.
func ClientEnvironmentSink(logger *zap.Logger, journal *savejournal.Journal) func(clientintegrity.EnvReport) {
	return func(r clientintegrity.EnvReport) {
		fields := []zap.Field{zap.Uint32("charID", r.CharacterID), zap.String("tools", r.ToolsString()),
			zap.Bool("debugger", r.Debugger), zap.Uint8("looks", r.Looks), zap.Duration("span", r.Span),
			zap.Bool("first", r.First)}
		if r.Tools != 0 || r.Debugger {
			logger.Warn("Client reported a memory tool or debugger", fields...)
		} else {
			logger.Info("Client environment report", fields...)
		}
		rec := &savejournal.EnvRecord{
			Time:   time.Now().UTC().Format("2006-01-02T15:04:05.000Z07:00"),
			CharID: r.CharacterID,
			Env: savejournal.Env{Tools: r.ToolsString(), Debugger: r.Debugger, Looks: r.Looks,
				Span: int64(r.Span / time.Second), First: r.First},
		}
		if err := journal.WriteEnv(rec); err != nil {
			logger.Warn("Failed to write save journal record", zap.Error(err), zap.Uint32("charID", r.CharacterID))
		}
	}
}
