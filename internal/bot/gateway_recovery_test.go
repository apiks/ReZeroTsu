package bot

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/gorilla/websocket"
)

// fakeGateway is a Discord gateway that scripts one behaviour per connection, in the order the shard connects.
type fakeGateway struct {
	t      *testing.T
	srv    *httptest.Server
	conns  atomic.Int32
	script []func(c *websocket.Conn)
}

func newFakeGateway(t *testing.T) *fakeGateway {
	t.Helper()
	g := &fakeGateway{t: t}
	upgrader := websocket.Upgrader{}
	mux := http.NewServeMux()
	mux.HandleFunc("/gateway", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"url": g.wsURL()})
	})
	mux.HandleFunc("/ws/", func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		n := int(g.conns.Add(1))
		if n > len(g.script) {
			return
		}
		g.script[n-1](c)
	})
	g.srv = httptest.NewServer(mux)
	t.Cleanup(g.srv.Close)

	prev := discordgo.EndpointGateway
	discordgo.EndpointGateway = g.srv.URL + "/gateway"
	t.Cleanup(func() { discordgo.EndpointGateway = prev })
	return g
}

func (g *fakeGateway) wsURL() string {
	return "ws" + strings.TrimPrefix(g.srv.URL, "http") + "/ws/"
}

func (g *fakeGateway) hello(c *websocket.Conn) {
	_ = c.WriteMessage(websocket.TextMessage, []byte(`{"op":10,"d":{"heartbeat_interval":45000}}`))
}

func (g *fakeGateway) ready(c *websocket.Conn) {
	_ = c.WriteMessage(websocket.TextMessage, []byte(fmt.Sprintf(
		`{"op":0,"s":1,"t":"READY","d":{"v":10,"session_id":"sess","resume_gateway_url":%q,"user":{"id":"1"}}}`,
		g.wsURL())))
}

// readOp returns the opcode of the next non-heartbeat payload the shard sends, or -1 when the connection ends.
func (g *fakeGateway) readOp(c *websocket.Conn) int {
	for {
		_, msg, err := c.ReadMessage()
		if err != nil {
			return -1
		}
		var p struct {
			Op int `json:"op"`
		}
		if err := json.Unmarshal(msg, &p); err != nil {
			return -1
		}
		if p.Op != 1 {
			return p.Op
		}
	}
}

// hold keeps the connection open until the shard closes it.
func (g *fakeGateway) hold(c *websocket.Conn) {
	for g.readOp(c) != -1 {
	}
}

func openTestSession(t *testing.T) *discordgo.Session {
	t.Helper()
	s, err := discordgo.New("Bot test")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Open(); err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		s.ShouldReconnectOnError = false
		_ = s.Close()
	})
	return s
}

// A shard whose resume is refused (Op 9 Invalid Session, sent in place of RESUMED) must identify again.
// Discord refuses a resume whenever the session has expired, so every long enough outage ends this way.
// Upstream discordgo deadlocks here; the fix is the patch in third_party/discordgo, which this test pins.
func TestShardReidentifiesWhenResumeIsRefused(t *testing.T) {
	g := newFakeGateway(t)
	reidentified := make(chan struct{})
	g.script = []func(*websocket.Conn){
		func(c *websocket.Conn) { // first connection: identify, READY, then the link drops
			g.hello(c)
			g.readOp(c)
			g.ready(c)
		},
		func(c *websocket.Conn) { // reconnect: the resume is refused
			g.hello(c)
			if op := g.readOp(c); op != 6 {
				t.Errorf("second connection: got op %d, want 6 (resume)", op)
			}
			_ = c.WriteMessage(websocket.TextMessage, []byte(`{"op":9,"d":false}`))
			g.hold(c)
		},
		func(c *websocket.Conn) { // the shard must come back with a fresh identify
			g.hello(c)
			if op := g.readOp(c); op != 2 {
				t.Errorf("third connection: got op %d, want 2 (identify)", op)
			}
			g.ready(c)
			close(reidentified)
			g.hold(c)
		},
	}

	openTestSession(t)

	select {
	case <-reidentified:
	case <-time.After(15 * time.Second):
		t.Fatalf("shard never identified again after a refused resume (connections made: %d)", g.conns.Load())
	}
}
