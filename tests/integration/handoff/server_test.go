//go:build darwin || linux

package handoff_test

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// appServer stands in for the Codex App Server behind the proxy. It lives in the
// test process, so its threads and turns survive an engine that does not. Its
// shapes are the ones the client reads: it is no evidence of what a real Codex
// answers.
type appServer struct {
	// The host facts it reports. Set them before the first connection.
	home        string
	projectID   string
	projectPath string
	model       string
	effort      string

	listener net.Listener
	serving  sync.WaitGroup
	released chan struct{}
	gone     int // listeners that gave up the socket's name

	mu          sync.Mutex
	open        map[net.Conn]*peer
	threads     []*thread
	resumeFault string
	counts      map[string]int // every mutation that reached the server
	listed      int            // every page of items that was asked for
	seen        map[string]int // the same by what the sender called it
	drops       map[string]bool
	holds       map[string]*hold
	nth         *counted
	delays      map[string]*delayed
	answers     int // replies to requests the server made
	joined      int // connections accepted
}

// peer is one connection; a frame is written whole, whoever sends it.
type peer struct {
	conn  net.Conn
	ready bool
	write sync.Mutex
}

type thread struct {
	id        string
	projectID string
	cwd       string
	model     string

	unloaded bool
	turns    []*servedTurn
}

type servedTurn struct {
	id     string
	status string
	final  string
	// clientID is what the sender of the first input called it, and named that of
	// each later one that was given a name.
	clientID string
	named    map[int]string
	inputs   []string
	// worked are the command and file change items the turn reports.
	worked []map[string]any
}

type hold struct {
	arrived chan struct{}
	release chan struct{}
}

// counted is a hold on the request that left counts down to.
type counted struct {
	left    int
	arrived chan string
	release chan struct{}
}

// delayed is a request the server has accepted and applies only when told to.
type delayed struct {
	arrived chan struct{}
	release chan struct{}
	applied chan struct{}
}

func serve(t *testing.T, socket string, s *appServer) {
	t.Helper()
	s.open = map[net.Conn]*peer{}
	s.seen = map[string]int{}
	s.counts, s.drops, s.holds, s.delays = map[string]int{}, map[string]bool{}, map[string]*hold{}, map[string]*delayed{}
	s.released = make(chan struct{})
	s.listen(t, socket)
	t.Cleanup(func() {
		close(s.released)
		_ = s.listener.Close()
		s.disconnect()
		s.serving.Wait()
	})
}

// listen takes the socket's name and serves what connects there.
func (s *appServer) listen(t *testing.T, socket string) {
	t.Helper()
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	s.listener = listener
	released := s.released
	s.serving.Add(1)
	go func() {
		defer s.serving.Done()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			p := &peer{conn: conn}
			s.mu.Lock()
			s.open[conn] = p
			s.joined++
			s.mu.Unlock()
			s.serving.Add(1)
			go func() {
				defer s.serving.Done()
				defer s.forget(p)
				s.converse(p, released)
			}()
		}
	}()
}

// leave gives up the socket's name. The connections stay, and the old socket
// keeps its inode, so that the next one cannot be given it again.
func (s *appServer) leave(t *testing.T, socket string) {
	t.Helper()
	s.gone++
	must(t, os.Rename(socket, socket+"."+strconv.Itoa(s.gone)))
	must(t, s.listener.Close())
}

// replace is another server under the same name, over the same threads.
func (s *appServer) replace(t *testing.T, socket string) {
	t.Helper()
	s.leave(t, socket)
	s.listen(t, socket)
}

// peers are the connections open now.
func (s *appServer) peers() []net.Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Collect(maps.Keys(s.open))
}

// left reports that none of those connections is open any more.
func (s *appServer) left(connections []net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !slices.ContainsFunc(connections, func(c net.Conn) bool { return s.open[c] != nil })
}

func (s *appServer) forget(p *peer) {
	_ = p.conn.Close()
	s.mu.Lock()
	delete(s.open, p.conn)
	s.mu.Unlock()
}

// converse serves one connection until either side ends it.
func (s *appServer) converse(p *peer, released <-chan struct{}) {
	reader := bufio.NewReader(p.conn)
	request, err := http.ReadRequest(reader)
	if err != nil || request.Method != http.MethodGet || request.URL.Path != "/rpc" || request.Header.Get("Upgrade") != "websocket" {
		return
	}
	accept := sha1.Sum([]byte(request.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	if _, err := fmt.Fprintf(p.conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", base64.StdEncoding.EncodeToString(accept[:])); err != nil {
		return
	}
	s.mu.Lock()
	p.ready = true
	s.mu.Unlock()
	for {
		raw, err := readFrame(reader)
		if err != nil {
			return
		}
		var message struct {
			ID     json.RawMessage
			Method string
			Params map[string]any
		}
		if json.Unmarshal(raw, &message) != nil {
			return
		}
		if message.Method == "" {
			s.mu.Lock()
			s.answers++
			s.mu.Unlock()
			continue
		}
		if message.ID == nil {
			continue // a notification: "initialized"
		}
		s.mu.Lock()
		late := s.delays[message.Method]
		delete(s.delays, message.Method)
		s.mu.Unlock()
		if late != nil {
			close(late.arrived)
			select {
			case <-late.release:
			case <-released:
				return
			}
		}
		reply := map[string]any{"id": message.ID}
		result, err := s.answer(message.Method, message.Params)
		if message.Method == "thread/resume" && err == nil {
			if p.send(map[string]any{
				"method": "thread/status/changed",
				"params": map[string]any{
					"threadId": message.Params["threadId"],
					"status":   map[string]any{"type": "idle"},
				},
			}) != nil {
				return
			}
		}
		if late != nil {
			close(late.applied)
		}
		if err != nil {
			reply["error"] = map[string]any{
				"code":    -32600,
				"message": err.Error(),
			}
		} else {
			reply["result"] = result
		}
		s.mu.Lock()
		held, dropped := s.holds[message.Method], s.drops[message.Method]
		delete(s.holds, message.Method)
		delete(s.drops, message.Method)
		var nth *counted
		if s.nth != nil {
			if s.nth.left--; s.nth.left == 0 {
				nth, s.nth = s.nth, nil
			}
		}
		s.mu.Unlock()
		if nth != nil {
			nth.arrived <- message.Method
			select {
			case <-nth.release:
			case <-released:
				return
			}
		}
		if held != nil {
			close(held.arrived)
			select {
			case <-held.release:
			case <-released:
				return
			}
		}
		if dropped || p.send(reply) != nil {
			return
		}
		if message.Method == "turn/start" && err == nil {
			s.tell("turn/started", message.Params["threadId"], result["turn"])
		}
	}
}

// answer applies one request and returns what the server would reply.
func (s *appServer) answer(method string, params map[string]any) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch method {
	case "thread/start", "thread/resume", "turn/start", "turn/steer", "turn/interrupt":
		s.counts[method]++
	}
	text := func(key string) string { value, _ := params[key].(string); return value }
	// A start names its message; a correction is known by its turn and its words,
	// so a test gives no two the same.
	switch name := text("clientUserMessageId"); {
	case method == "turn/start" && name != "":
		s.seen[method+" "+name]++
	case method == "turn/steer":
		s.seen[method+" "+text("expectedTurnId")+" "+strings.Join(inputs(params), " ")]++
	}
	switch method {
	case "initialize":
		// "macos" on every system: the client accepts nothing else. A run on
		// Linux is no evidence of a Linux app server.
		return map[string]any{
			"codexHome":      s.home,
			"platformFamily": "unix",
			"platformOs":     "macos",
			"userAgent":      "app-server-stand-in",
		}, nil
	case "model/list":
		return page(params, []any{map[string]any{
			"id":                        "catalogue-" + s.model,
			"model":                     s.model,
			"displayName":               "Stand-in model",
			"hidden":                    false,
			"supportedReasoningEfforts": []any{map[string]any{"reasoningEffort": s.effort}},
			"defaultReasoningEffort":    s.effort,
		}}), nil
	case "project/list":
		return page(params, []any{map[string]any{
			"id":    s.projectID,
			"roots": []any{map[string]any{"path": s.projectPath}},
		}}), nil
	case "thread/start":
		if text("projectId") != s.projectID {
			return nil, errors.New("unknown project")
		}
		started := &thread{
			id:        "thread-" + strconv.Itoa(len(s.threads)+1),
			projectID: s.projectID,
			cwd:       text("cwd"),
			model:     text("model"),
		}
		s.threads = append(s.threads, started)
		return s.loaded(started, text("sandbox"), text("approvalPolicy")), nil
	}
	found := s.find(text("threadId"))
	if found == nil {
		return nil, errors.New("unknown thread or method")
	}
	active := found.active()
	switch method {
	case "thread/resume":
		if params["excludeTurns"] != true || text("cwd") != found.cwd || text("model") != found.model {
			return nil, errors.New("resume settings differ")
		}
		if s.resumeFault == "refused" {
			return nil, errors.New("resume refused")
		}
		found.unloaded = false
		reply := s.loaded(found, text("sandbox"), text("approvalPolicy"))
		if s.resumeFault == "folder" {
			reply["cwd"] = found.cwd + "/other"
		}
		if s.resumeFault == "thread model" {
			reply["thread"].(map[string]any)["model"] = "other"
		}
		if s.resumeFault == "thread folder" {
			reply["thread"].(map[string]any)["cwd"] = found.cwd + "/other"
		}
		return reply, nil
	case "turn/start":
		if found.unloaded {
			return nil, errors.New("thread is not loaded")
		}
		if active != nil {
			return nil, errors.New("a turn is active")
		}
		started := &servedTurn{
			id:       found.id + "-turn-" + strconv.Itoa(len(found.turns)+1),
			status:   "inProgress",
			inputs:   inputs(params),
			clientID: text("clientUserMessageId"),
		}
		found.turns = append(found.turns, started)
		return map[string]any{"turn": started.describe()}, nil
	case "turn/steer":
		if active == nil || text("expectedTurnId") != active.id {
			return nil, errors.New("not the active turn")
		}
		if name := text("clientUserMessageId"); name != "" {
			if active.named == nil {
				active.named = map[int]string{}
			}
			active.named[len(active.inputs)] = name
		}
		active.inputs = append(active.inputs, inputs(params)...)
		return map[string]any{"turnId": active.id}, nil
	case "turn/interrupt":
		// Acknowledged only: the turn ends when the script says how.
		if active == nil || text("turnId") != active.id {
			return nil, errors.New("not the active turn")
		}
		return map[string]any{}, nil
	case "thread/read":
		return map[string]any{"thread": s.describe(found)}, nil
	case "thread/turns/list":
		rows := []any{}
		for _, each := range found.turns {
			rows = append(rows, each.describe())
		}
		if text("sortDirection") == "desc" {
			slices.Reverse(rows)
		}
		return page(params, rows), nil
	case "thread/items/list":
		s.listed++
		rows := []any{}
		for _, each := range found.turns {
			if each.id != text("turnId") {
				continue
			}
			for n, input := range each.inputs {
				name := each.named[n]
				if n == 0 {
					name = each.clientID
				}
				var clientID any
				if name != "" {
					clientID = name
				}
				rows = append(rows, map[string]any{
					"turnId": each.id,
					"item": map[string]any{
						"id":       each.id + "-input-" + strconv.Itoa(n+1),
						"type":     "userMessage",
						"clientId": clientID,
						"content":  []any{map[string]any{"type": "text", "text": input, "text_elements": []any{}}},
					},
				})
			}
			for _, item := range each.worked {
				rows = append(rows, map[string]any{
					"turnId": each.id,
					"item":   item,
				})
			}
			if each.status == "completed" {
				rows = append(rows, map[string]any{
					"turnId": each.id,
					"item": map[string]any{
						"id":    each.id + "-final",
						"type":  "agentMessage",
						"phase": "final_answer",
						"text":  each.final,
					},
				})
			}
		}
		return page(params, rows), nil
	}
	return nil, errors.New("unknown method")
}

// page returns the rows from the cursor up to the limit.
func page(params map[string]any, rows []any) map[string]any {
	cursor, _ := params["cursor"].(string)
	from, _ := strconv.Atoi(cursor)
	from = min(max(from, 0), len(rows))
	to := len(rows)
	if limit, ok := params["limit"].(float64); ok && limit > 0 {
		to = min(to, from+int(limit))
	}
	var next any
	if to < len(rows) {
		next = strconv.Itoa(to)
	}
	return map[string]any{
		"data":       rows[from:to],
		"nextCursor": next,
	}
}

func inputs(params map[string]any) (texts []string) {
	list, _ := params["input"].([]any)
	for _, each := range list {
		item, _ := each.(map[string]any)
		text, _ := item["text"].(string)
		texts = append(texts, text)
	}
	return texts
}

func (s *appServer) loaded(found *thread, sandbox, approval string) map[string]any {
	kind := map[string]string{
		"read-only":       "readOnly",
		"workspace-write": "workspaceWrite",
	}[sandbox]
	return map[string]any{
		"thread":         s.describe(found),
		"cwd":            found.cwd,
		"model":          found.model,
		"approvalPolicy": approval,
		"sandbox":        map[string]any{"type": kind},
	}
}

func (s *appServer) describe(t *thread) map[string]any {
	return map[string]any{
		"id":        t.id,
		"projectId": t.projectID,
		"cwd":       t.cwd,
		"model":     t.model,
	}
}

func (s *appServer) find(id string) *thread {
	for _, each := range s.threads {
		if each.id == id {
			return each
		}
	}
	return nil
}

func (t *thread) active() *servedTurn {
	if n := len(t.turns); n > 0 && t.turns[n-1].status == "inProgress" {
		return t.turns[n-1]
	}
	return nil
}

func (t *servedTurn) describe() map[string]any {
	return map[string]any{
		"id":     t.id,
		"status": t.status,
	}
}

// The script. Every control acts on the server only: no engine takes part.

func (s *appServer) unload(t *testing.T, id, fault string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	found := s.find(id)
	if found == nil || found.active() != nil {
		t.Fatal("no idle thread to unload", id)
	}
	found.unloaded = true
	s.resumeFault = fault
}

// drop accepts the next request of method and closes its connection unanswered.
func (s *appServer) drop(method string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drops[method] = true
}

// hold delays the reply to the next request of method. arrived closes once the
// server has accepted the request; release sends the reply.
func (s *appServer) hold(method string) (arrived <-chan struct{}, release func()) {
	held := &hold{make(chan struct{}), make(chan struct{})}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holds[method] = held
	return held.arrived, sync.OnceFunc(func() { close(held.release) })
}

// holdNth delays the reply to the nth request from here on, whatever it asks.
// arrived tells its method once the server has accepted it.
func (s *appServer) holdNth(n int) (arrived <-chan string, release func()) {
	held := &counted{n, make(chan string, 1), make(chan struct{})}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nth = held
	return held.arrived, sync.OnceFunc(func() { close(held.release) })
}

// delay accepts the next request of method and applies it only when run is
// called, which returns once it has: its sender may be long gone.
func (s *appServer) delay(method string) (arrived <-chan struct{}, run func()) {
	late := &delayed{make(chan struct{}), make(chan struct{}), make(chan struct{})}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.delays[method] = late
	return late.arrived, sync.OnceFunc(func() {
		close(late.release)
		<-late.applied
	})
}

// startByHand is the owner starting a turn of a thread in Codex itself.
func (s *appServer) startByHand(t *testing.T, threadID, text string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	found := s.find(threadID)
	if found == nil || found.active() != nil {
		t.Fatal("no idle thread to type into", threadID)
	}
	found.turns = append(found.turns, &servedTurn{
		id:       found.id + "-turn-" + strconv.Itoa(len(found.turns)+1),
		status:   "inProgress",
		inputs:   []string{text},
		clientID: "codex-window-message",
	})
}

// work has the active turn of a thread report one successful command and one
// completed change of a file.
func (s *appServer) work(t *testing.T, threadID, path string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	found := s.find(threadID)
	if found == nil || found.active() == nil {
		t.Fatal("no active turn to work in", threadID)
	}
	turn := found.active()
	turn.worked = append(turn.worked,
		map[string]any{
			"id":       turn.id + "-command",
			"type":     "commandExecution",
			"status":   "completed",
			"exitCode": 0,
			"command":  "go test ./...",
		},
		map[string]any{
			"id":      turn.id + "-change",
			"type":    "fileChange",
			"status":  "completed",
			"changes": []any{map[string]any{"path": path, "kind": map[string]any{"type": "update"}, "diff": "-a\n+b\n"}},
		})
}

// grow has the active turn of a thread report that many more items.
func (s *appServer) grow(t *testing.T, threadID string, items int) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	found := s.find(threadID)
	if found == nil || found.active() == nil {
		t.Fatal("no active turn to grow", threadID)
	}
	turn := found.active()
	for range items {
		turn.worked = append(turn.worked, map[string]any{
			"id":   turn.id + "-reasoning-" + strconv.Itoa(len(turn.worked)+1),
			"type": "reasoning",
		})
	}
}

// move is the owner giving the folder to another project. A thread stays with the
// project it was started in.
func (s *appServer) move(projectID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projectID = projectID
}

// disconnect closes every connection; threads and turns stay.
func (s *appServer) disconnect() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for conn := range s.open {
		_ = conn.Close()
	}
}

func (s *appServer) finish(t *testing.T, threadID, final string) {
	t.Helper()
	s.end(t, threadID, "completed", final)
}

func (s *appServer) fail(t *testing.T, threadID string) {
	t.Helper()
	s.end(t, threadID, "failed", "")
}

func (s *appServer) interrupt(t *testing.T, threadID string) {
	t.Helper()
	s.end(t, threadID, "interrupted", "")
}

func (s *appServer) end(t *testing.T, threadID, status, final string) {
	t.Helper()
	s.mu.Lock()
	var active *servedTurn
	if found := s.find(threadID); found != nil {
		active = found.active()
	}
	if active == nil {
		s.mu.Unlock()
		t.Fatal("no active turn to end on", threadID)
	}
	active.status, active.final = status, final
	ended := active.describe()
	s.mu.Unlock()
	s.tell("turn/completed", threadID, ended)
}

// askApproval asks every connected client to approve a command of the active turn.
func (s *appServer) askApproval(t *testing.T, threadID string) {
	t.Helper()
	s.mu.Lock()
	var active *servedTurn
	if found := s.find(threadID); found != nil {
		active = found.active()
	}
	s.mu.Unlock()
	if active == nil {
		t.Fatal("no active turn to ask for on", threadID)
	}
	sent := s.broadcast(map[string]any{
		"id":     "approval-" + active.id,
		"method": "item/commandExecution/requestApproval",
		"params": map[string]any{"threadId": threadID, "turnId": active.id, "itemId": active.id + "-command"},
	})
	if sent != 1 {
		t.Fatal("the approval request did not reach the one client", sent)
	}
}

// changeAccount tells every connected client that the signed-in account changed.
func (s *appServer) changeAccount() {
	s.broadcast(map[string]any{
		"method": "account/updated",
		"params": map[string]any{},
	})
}

func (s *appServer) tell(method string, threadID, turn any) {
	s.broadcast(map[string]any{
		"method": method,
		"params": map[string]any{"threadId": threadID, "turn": turn},
	})
}

// broadcast sends to every connected client and counts the sends that succeeded.
func (s *appServer) broadcast(message map[string]any) (sent int) {
	s.mu.Lock()
	var ready []*peer
	for _, p := range s.open {
		if p.ready {
			ready = append(ready, p)
		}
	}
	s.mu.Unlock()
	for _, p := range ready {
		if p.send(message) == nil { // a client that left is told nothing
			sent++
		}
	}
	return sent
}

// What the server saw.

// mutations counts the thread/start, thread/resume, turn/start, turn/steer and turn/interrupt
// requests that reached the server, whether or not their reply did.
func (s *appServer) mutations() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.counts)
}

// repeated names every start and correction that reached the server more than
// once.
func (s *appServer) repeated() (again []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, times := range s.seen {
		if times > 1 {
			again = append(again, name)
		}
	}
	return again
}

// turns copies the turns of one thread, oldest first.
func (s *appServer) turns(threadID string) (out []servedTurn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if found := s.find(threadID); found != nil {
		for _, each := range found.turns {
			copied := *each
			copied.inputs = slices.Clone(each.inputs)
			out = append(out, copied)
		}
	}
	return out
}

func (s *appServer) answered() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answers
}

// pages is how many pages of items were asked for.
func (s *appServer) pages() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listed
}

// connections counts the proxies that reached the server.
func (s *appServer) connections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.joined
}

// The WebSocket frames of RFC 6455 that the client exchanges: final text frames,
// masked from the client and plain from the server.

func readFrame(r io.Reader) ([]byte, error) {
	var head [2]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	if head[0] != 0x81 || head[1]&0x80 == 0 {
		return nil, errors.New("not a whole masked text frame")
	}
	size := uint64(head[1] & 127)
	switch size {
	case 126:
		var n [2]byte
		if _, err := io.ReadFull(r, n[:]); err != nil {
			return nil, err
		}
		size = uint64(binary.BigEndian.Uint16(n[:]))
	case 127:
		var n [8]byte
		if _, err := io.ReadFull(r, n[:]); err != nil {
			return nil, err
		}
		size = binary.BigEndian.Uint64(n[:])
	}
	if size > 8<<20 {
		return nil, errors.New("frame too large")
	}
	var mask [4]byte
	if _, err := io.ReadFull(r, mask[:]); err != nil {
		return nil, err
	}
	data := make([]byte, int(size))
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, err
	}
	for i := range data {
		data[i] ^= mask[i%4]
	}
	return data, nil
}

func (p *peer) send(message map[string]any) error {
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	frame := []byte{0x81}
	switch {
	case len(data) < 126:
		frame = append(frame, byte(len(data)))
	case len(data) <= 65535:
		frame = binary.BigEndian.AppendUint16(append(frame, 126), uint16(len(data)))
	default:
		frame = binary.BigEndian.AppendUint64(append(frame, 127), uint64(len(data)))
	}
	p.write.Lock()
	defer p.write.Unlock()
	_, err = p.conn.Write(append(frame, data...))
	return err
}
