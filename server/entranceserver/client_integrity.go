package entranceserver

import (
	"context"
	"encoding/hex"
	"errors"
	"erupe-ce/common/clientintegrity"
	"go.uber.org/zap"
	"io"
	"net"
	"time"
)

func (s *Server) handleClientIntegrity(conn net.Conn, header []byte) {
	if s.integrity == nil {
		return
	}
	deadline := time.Now().Add(5 * time.Second)
	if conn.SetDeadline(deadline) != nil {
		return
	}
	b := make([]byte, clientintegrity.HelloSize)
	copy(b, header)
	if _, err := io.ReadFull(conn, b[8:]); err != nil {
		s.logger.Info("Client integrity hello incomplete", zap.Error(err))
		return
	}
	h, err := clientintegrity.ParseHello(b)
	if err != nil {
		s.logger.Warn("Client integrity hello malformed")
		return
	}
	repo, ok := s.sessionRepo.(privilegeSessionRepo)
	if !ok {
		s.logger.Error("Client integrity needs the account privilege session repository")
		return
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	session, err := repo.GetAccountPrivilege(ctx, h.TokenID, h.CharacterID, time.Now(), s.erupeConfig.Sign.SessionTokenExpiry())
	cancel()
	if err != nil {
		// An expired or unknown login, or a character that is not the
		// account's. The client reports this as a failed login and exits.
		s.logger.Info("Client integrity refused: login not found", zap.Uint32("charID", h.CharacterID),
			zap.Uint32("tokenID", h.TokenID), zap.Error(err))
		return
	}
	if !h.Authenticate(session.Token) {
		s.logger.Warn("Client integrity refused: hello not signed with the login token", zap.Uint32("charID", h.CharacterID))
		return
	}
	// Manager owns all active channel disconnects; failure never writes a player
	// save or bans the account. No secrets or packet bodies are logged here.
	err = s.integrity.Serve(conn, h, session.Token)
	reason := clientintegrity.ReasonOf(err)
	fields := []zap.Field{zap.Uint32("charID", h.CharacterID), zap.String("reason", reason), zap.Error(err)}
	if errors.Is(err, clientintegrity.ErrUnknownBuild) {
		// The start of the build id the client measured, to match against
		// the release manifests.
		fields = append(fields, zap.String("build", hex.EncodeToString(h.BuildID[:8])))
	}
	switch reason {
	case clientintegrity.ReasonRejected, clientintegrity.ReasonTimeout:
		s.logger.Warn("Client integrity check failed", fields...)
	default:
		s.logger.Info("Client integrity connection ended", fields...)
	}
}
