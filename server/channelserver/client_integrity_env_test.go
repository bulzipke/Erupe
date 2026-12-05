package channelserver

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"erupe-ce/common/clientintegrity"
	"erupe-ce/common/savejournal"
	"erupe-ce/network/mhfpacket"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestClientEnvironmentSinkWritesJournalLinesAndLogs(t *testing.T) {
	core, logs := observer.New(zapcore.InfoLevel)
	out := &journalBuffer{}
	sink := ClientEnvironmentSink(zap.New(core), savejournal.NewWriter(out))

	sink(clientintegrity.EnvReport{TokenID: 9, CharacterID: 42, Env: clientintegrity.Env{Looks: 1}, First: true})
	sink(clientintegrity.EnvReport{TokenID: 9, CharacterID: 42,
		Env: clientintegrity.Env{Tools: 5, Debugger: true, Looks: 10, Span: 600 * time.Second}})

	lines := bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n"))
	if len(lines) != 2 {
		t.Fatalf("journal lines = %q", out.String())
	}
	var first, second savejournal.EnvRecord
	if err := json.Unmarshal(lines[0], &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(lines[1], &second); err != nil {
		t.Fatal(err)
	}
	if first.V != savejournal.RecordVersion || first.Kind != "env" || first.CharID != 42 || first.Time == "" ||
		first.Env != (savejournal.Env{Tools: "-", Looks: 1, First: true}) {
		t.Fatalf("first line = %+v", first)
	}
	if second.Env != (savejournal.Env{Tools: "ce:p,ce:m", Debugger: true, Looks: 10, Span: 600}) {
		t.Fatalf("second line = %+v", second)
	}
	// A clean first report is not a warning; a tool or a debugger is.
	entries := logs.AllUntimed()
	if len(entries) != 2 || entries[0].Level != zapcore.InfoLevel || entries[0].Message != "Client environment report" ||
		entries[1].Level != zapcore.WarnLevel || entries[1].Message != "Client reported a memory tool or debugger" {
		t.Fatalf("log entries = %+v", entries)
	}
}

func TestClientEnvironmentSinkWithoutJournal(t *testing.T) {
	core, logs := observer.New(zapcore.InfoLevel)
	ClientEnvironmentSink(zap.New(core), nil)(clientintegrity.EnvReport{CharacterID: 42, Env: clientintegrity.Env{Tools: 1, Looks: 1}, First: true})
	if logs.Len() != 1 {
		t.Fatalf("log entries = %d", logs.Len())
	}
}

func TestSaveRecordsNoLongerCarryEnvironmentEvents(t *testing.T) {
	session, _, out, stored := journalTestSession(t, 1000)
	handleMsgMhfSavedata(session, &mhfpacket.MsgMhfSavedata{AckHandle: 1, RawDataPayload: stored})
	records := out.records(t)
	if len(records) != 1 || records[0].V != savejournal.RecordVersion {
		t.Fatalf("records = %+v", records)
	}
	for _, e := range records[0].Activity.Events {
		if e.Kind == "env" {
			t.Fatalf("a save record carried an environment event: %+v", e)
		}
	}
}

func TestIntegrityEndIsLoggedByReason(t *testing.T) {
	for _, c := range []struct {
		reason error
		level  zapcore.Level
		msg    string
	}{
		{clientintegrity.ErrBadProof, zapcore.WarnLevel, "Disconnecting channel: client integrity check failed"},
		{clientintegrity.ErrShutdown, zapcore.InfoLevel, "Disconnecting channel: client integrity connection ended"},
		{nil, zapcore.InfoLevel, "Disconnecting channel: client integrity connection ended"},
	} {
		core, logs := observer.New(zapcore.InfoLevel)
		s := &Session{logger: zap.New(core)}
		s.logIntegrityEnd(42, c.reason)
		entries := logs.AllUntimed()
		if len(entries) != 1 || entries[0].Level != c.level || entries[0].Message != c.msg ||
			entries[0].ContextMap()["reason"] != clientintegrity.ReasonOf(c.reason) {
			t.Fatalf("reason %v logged as %+v", c.reason, entries)
		}
	}
}
