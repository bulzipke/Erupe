package clientintegrity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"
)

// envProof is the answer of a client that carries its environment report.
func envProof(ch, image []byte, debugger bool, tools, looks byte) []byte {
	b := make([]byte, EnvProofSize)
	copy(b, "ERUINP02")
	copy(b[8:12], ch[32:36])
	copy(b[12:44], ch[44:76])
	hash := sha256.New()
	hash.Write(ch[:ChallengeBody])
	hash.Write(image)
	copy(b[44:76], hash.Sum(nil))
	if debugger {
		b[77] = 1
	}
	b[78], b[79] = tools, looks
	copy(b[80:], mac(b[:80], testToken))
	return b
}

// answer completes one challenge with the proof build returns.
func answer(t *testing.T, c net.Conn, build func(ch []byte) []byte) {
	t.Helper()
	c.SetDeadline(time.Now().Add(time.Second))
	ch := make([]byte, ChallengeSize)
	if _, e := io.ReadFull(c, ch); e != nil {
		t.Fatal(e)
	}
	if _, e := c.Write(build(ch)); e != nil {
		t.Fatal(e)
	}
	ack := make([]byte, ChallengeSize)
	if _, e := io.ReadFull(c, ack); e != nil {
		t.Fatal(e)
	}
	if string(ack[:8]) != "ERUINA01" {
		t.Fatal("ack")
	}
}

func TestChallengeOffersEnvAndBothProofFormsVerify(t *testing.T) {
	m, h, image, _ := fixture(t)
	ch, e := m.challenge(h, 1)
	if e != nil {
		t.Fatal(e)
	}
	if string(ch[44:52]) != "ERUENV02" {
		t.Fatalf("challenge nonce does not offer env proofs: %x", ch[44:52])
	}
	// The rest of the nonce is still fresh for every challenge.
	other, _ := m.challenge(h, 1)
	if string(ch[52:76]) == string(other[52:76]) {
		t.Fatal("nonce repeated")
	}

	plain := proof(ch, image)
	if !verifyProof(plain, ch, image, testToken) {
		t.Fatal("an older client's plain proof was refused")
	}
	if _, ok := proofEnv(plain); ok {
		t.Fatal("a plain proof produced a report")
	}

	p := envProof(ch, image, true, 0b10011, 7)
	if !verifyProof(p, ch, image, testToken) {
		t.Fatal("valid env proof refused")
	}
	env, ok := proofEnv(p)
	if !ok || !env.Debugger || env.Tools != 0b10011 || env.Looks != 7 || env.ToolsString() != "ce:p,ce:w,am:w" {
		t.Fatalf("report = %+v", env)
	}
	// The report is inside the MAC: no byte of the proof can be changed.
	for i := range p {
		p[i] ^= 1
		if verifyProof(p, ch, image, testToken) {
			t.Fatalf("accepted byte %d", i)
		}
		p[i] ^= 1
	}
	// A form is its magic and its length together.
	long := append(append([]byte(nil), plain...), 0, 0, 0, 0)
	short := append([]byte(nil), p[:ProofSize]...)
	if verifyProof(long, ch, image, testToken) || verifyProof(short, ch, image, testToken) {
		t.Fatal("magic and length mismatch accepted")
	}
	next, _ := m.challenge(h, 2)
	if verifyProof(p, next, image, testToken) {
		t.Fatal("replay")
	}
}

func TestEnvToolsString(t *testing.T) {
	for tools, want := range map[uint8]string{0: "-", 1: "ce:p", 4: "ce:m", 8 | 16: "am:p,am:w", 31: "ce:p,ce:w,ce:m,am:p,am:w", 0x80 | 2: "ce:w,bit7"} {
		if got := (Env{Tools: tools}).ToolsString(); got != want {
			t.Fatalf("tools %#x = %q, want %q", tools, got, want)
		}
	}
}

// sinkRecorder collects what the manager passes to its environment sink.
type sinkRecorder struct {
	mu      sync.Mutex
	reports []EnvReport
}

func (r *sinkRecorder) add(e EnvReport) { r.mu.Lock(); r.reports = append(r.reports, e); r.mu.Unlock() }
func (r *sinkRecorder) got() []EnvReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]EnvReport(nil), r.reports...)
}

func TestEnvReportsGoToTheSinkFirstThenChanges(t *testing.T) {
	m, h, image, _ := fixture(t)
	m.interval = 20 * time.Millisecond
	m.timeout = 500 * time.Millisecond
	var rec sinkRecorder
	m.SetEnvironmentSink(rec.add)
	server, client := net.Pipe()
	defer client.Close()
	done := make(chan error, 1)
	go func() { done <- m.Serve(server, h, testToken) }()

	// No channel is bound yet: the player is still at the login screens.
	answer(t, client, func(ch []byte) []byte { return envProof(ch, image, false, 0, 1) })  // first, clean
	answer(t, client, func(ch []byte) []byte { return envProof(ch, image, false, 0, 9) })  // same state: nothing
	answer(t, client, func(ch []byte) []byte { return envProof(ch, image, false, 0, 0) })  // no look: nothing
	answer(t, client, func(ch []byte) []byte { return envProof(ch, image, false, 3, 10) }) // a tool appears
	answer(t, client, func(ch []byte) []byte { return proof(ch, image) })                  // an older client's answer: nothing
	answer(t, client, func(ch []byte) []byte { return envProof(ch, image, false, 3, 10) }) // still there: nothing
	answer(t, client, func(ch []byte) []byte { return envProof(ch, image, true, 3, 4) })   // a debugger joins
	answer(t, client, func(ch []byte) []byte { return envProof(ch, image, false, 0, 10) }) // all gone
	client.Close()
	if e := wait(t, done); ReasonOf(e) != ReasonClosed {
		t.Fatalf("connection end = %v", e)
	}

	got := rec.got()
	if len(got) != 4 {
		t.Fatalf("reports = %+v", got)
	}
	for _, r := range got {
		if r.TokenID != 123 || r.CharacterID != 456 {
			t.Fatalf("report names the wrong session: %+v", r)
		}
	}
	first, tool, both, clean := got[0], got[1], got[2], got[3]
	if !first.First || first.Tools != 0 || first.Debugger || first.Looks != 1 || first.Span != 0 {
		t.Fatalf("first report = %+v", first)
	}
	if tool.First || tool.Tools != 3 || tool.Debugger || tool.Looks != 10 || tool.Span <= 0 {
		t.Fatalf("tool report = %+v", tool)
	}
	if both.Tools != 3 || !both.Debugger || both.Looks != 4 {
		t.Fatalf("debugger report = %+v", both)
	}
	if clean.Tools != 0 || clean.Debugger || clean.First {
		t.Fatalf("clean report = %+v", clean)
	}
}

func TestEnvReportsStartOverForEachGameRun(t *testing.T) {
	m, h, image, _ := fixture(t)
	m.interval = 20 * time.Millisecond
	m.timeout = 500 * time.Millisecond
	var rec sinkRecorder
	m.SetEnvironmentSink(rec.add)
	for run := 0; run < 2; run++ {
		server, client := net.Pipe()
		done := make(chan error, 1)
		go func() { done <- m.Serve(server, h, testToken) }()
		answer(t, client, func(ch []byte) []byte { return envProof(ch, image, false, 1, 1) })
		answer(t, client, func(ch []byte) []byte { return envProof(ch, image, false, 1, 1) })
		client.Close()
		wait(t, done)
	}
	got := rec.got()
	if len(got) != 2 || !got[0].First || !got[1].First || got[0].Tools != 1 || got[1].Tools != 1 {
		t.Fatalf("a new game run must report its first state again: %+v", got)
	}
}

func TestPlainProofClientReportsNothing(t *testing.T) {
	m, h, image, key := fixture(t)
	m.interval = 20 * time.Millisecond
	m.timeout = 500 * time.Millisecond
	var rec sinkRecorder
	m.SetEnvironmentSink(rec.add)
	server, client := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- m.Serve(server, h, testToken) }()
	round(t, client, image, key)
	round(t, client, image, key)
	client.Close()
	wait(t, done)
	if got := rec.got(); len(got) != 0 {
		t.Fatalf("a plain-proof client produced reports: %+v", got)
	}
}

func TestReasonOfSeparatesFailedChecksFromGoneClients(t *testing.T) {
	reset := &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}
	dead := &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ETIMEDOUT)}
	deadline := &net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded}
	for _, c := range []struct {
		err  error
		want string
	}{
		{nil, ReasonClosed},
		{io.EOF, ReasonClosed},
		{reset, ReasonClosed},
		{dead, ReasonClosed},
		{net.ErrClosed, ReasonClosed},
		{io.ErrClosedPipe, ReasonClosed},
		{deadline, ReasonTimeout},
		{ErrRejected, ReasonRejected},
		{ErrBadProof, ReasonRejected},
		{ErrUnknownBuild, ReasonRejected},
		{ErrDuplicateSession, ReasonRejected},
		{ErrUnsolicitedProof, ReasonRejected},
		{ErrShutdown, ReasonShutdown},
		{io.ErrShortWrite, ReasonError},
	} {
		if got := ReasonOf(c.err); got != c.want {
			t.Fatalf("ReasonOf(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}

func TestChannelLearnsWhyTheIntegrityConnectionEnded(t *testing.T) {
	m, h, image, key := fixture(t)
	m.interval = 20 * time.Millisecond
	m.timeout = 500 * time.Millisecond
	server, client := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- m.Serve(server, h, testToken) }()
	round(t, client, image, key)
	reasons := make(chan error, 1)
	attached := make(chan error, 1)
	go func() {
		_, e := m.Attach(context.Background(), SessionKey(123, 456, testToken), func(reason error) { reasons <- reason })
		attached <- e
	}()
	round(t, client, image, key)
	if e := wait(t, attached); e != nil {
		t.Fatal(e)
	}
	client.Close() // the game exits
	wait(t, done)
	select {
	case r := <-reasons:
		if ReasonOf(r) != ReasonClosed {
			t.Fatalf("a game exit was reported as %q (%v)", ReasonOf(r), r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("channel never told")
	}

	// Server shutdown is its own reason.
	s2, c2 := net.Pipe()
	defer c2.Close()
	d2 := make(chan error, 1)
	go func() { d2 <- m.Serve(s2, h, testToken) }()
	round(t, c2, image, key)
	go func() {
		_, e := m.Attach(context.Background(), SessionKey(123, 456, testToken), func(reason error) { reasons <- reason })
		attached <- e
	}()
	round(t, c2, image, key)
	if e := wait(t, attached); e != nil {
		t.Fatal(e)
	}
	m.Close()
	wait(t, d2)
	if r := <-reasons; ReasonOf(r) != ReasonShutdown {
		t.Fatalf("shutdown was reported as %v", r)
	}
}

func TestUnknownBuildIsRefusedByName(t *testing.T) {
	m, h, _, _ := fixture(t)
	h.BuildID[0] ^= 1
	server, client := net.Pipe()
	defer client.Close()
	if e := m.Serve(server, h, testToken); !errors.Is(e, ErrUnknownBuild) || ReasonOf(e) != ReasonRejected {
		t.Fatalf("unknown build = %v", e)
	}
}

func TestCrossLanguageEnvProofVector(t *testing.T) {
	raw, e := os.ReadFile("testdata/vectors.json")
	if e != nil {
		t.Fatal(e)
	}
	var data map[string]string
	if e = json.Unmarshal(raw, &data); e != nil {
		t.Fatal(e)
	}
	value := func(name string) []byte {
		b, e := hex.DecodeString(data[name])
		if e != nil || len(b) == 0 {
			t.Fatalf("vector %s: %v", name, e)
		}
		return b
	}
	ch, image, p := value("challenge"), value("image"), value("proof_env")
	if !verifyProof(p, ch, image, testToken) {
		t.Fatal("C++/Python env proof")
	}
	env, ok := proofEnv(p)
	if !ok || !env.Debugger || env.Tools != 3 || env.Looks != 7 {
		t.Fatalf("vector report = %+v", env)
	}
	// The Go side builds the same bytes as the other two.
	if string(envProof(ch, image, true, 3, 7)) != string(p) {
		t.Fatal("Go env proof differs from the shared vector")
	}
}
