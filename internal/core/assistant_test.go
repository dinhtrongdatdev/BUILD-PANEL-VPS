package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"vpanel/internal/ai"
	"vpanel/internal/rpc"
)

// fakeAI answers each question of the panel with the next of its replies.
type fakeAI struct {
	mu      sync.Mutex
	replies []string // the "message" of a choice
	got     []map[string]any
	hold    chan struct{}
}

func (f *fakeAI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	if strings.HasSuffix(r.URL.Path, "/models") {
		_, _ = io.WriteString(w, `{"data":[{"id":"m2"},{"id":"m1"}]}`)
		return
	}
	var v map[string]any
	_ = json.Unmarshal(b, &v)
	f.mu.Lock()
	f.got = append(f.got, v)
	m := `{"role":"assistant","content":"xong"}`
	if len(f.replies) > 0 {
		m, f.replies = f.replies[0], f.replies[1:]
	}
	hold := f.hold
	f.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-r.Context().Done():
			return
		}
	}
	_, _ = fmt.Fprintf(w, `{"choices":[{"message":%s}],"usage":{"prompt_tokens":100,"completion_tokens":20,"cost":0.01}}`, m)
}

func (f *fakeAI) say(replies ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies, f.got = replies, nil
}

func (f *fakeAI) sent() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	// What the panel wrote: the model's own words go back to it as they are.
	var own []any
	for _, g := range f.got {
		for _, m := range g["messages"].([]any) {
			if _, called := m.(map[string]any)["tool_calls"]; !called {
				own = append(own, m)
			}
		}
	}
	b, _ := json.Marshal(own)
	return string(b)
}

func toolCall(name, args string) string {
	b, _ := json.Marshal(args)
	return `{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"` + name + `","arguments":` + string(b) + `}}]}`
}

func aiHarness(t *testing.T) (*Core, *fakeAI, *harness) {
	t.Helper()
	h := newHarness(t)
	f := &fakeAI{}
	s := httptest.NewServer(f)
	t.Cleanup(s.Close)
	ctx := context.Background()
	req := &rpc.AIConf{On: true, Provider: ai.Other, Base: s.URL + "/v1/", Key: "sk-the-key-of-the-admin", Model: "m1", Logs: true, Limit: 100000, LimitUSD: 1}
	v, err := h.core.aiSet(ctx, nil, req)
	if err != nil {
		t.Fatal(err)
	}
	if !v.HasKey || v.Key != "" || v.Used.In != 100 {
		t.Fatalf("%+v", v)
	}
	return h.core, f, h
}

func aiWait(t *testing.T, c *Core, chat int64) rpc.AIMessage {
	t.Helper()
	for i := 0; i < 500; i++ {
		r, err := c.aiChat(context.Background(), nil, &rpc.AIChatReq{ID: chat})
		if err != nil {
			t.Fatal(err)
		}
		if !r.Running {
			return r.Messages[len(r.Messages)-1]
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the answer never came")
	return rpc.AIMessage{}
}

func TestAIAnswer(t *testing.T) {
	c, f, _ := aiHarness(t)
	ctx := context.Background()
	if _, err := c.db.ExecContext(ctx, `INSERT INTO projects(name, settings, created_at) VALUES ('api', '{}', 1)`); err != nil {
		t.Fatal(err)
	}
	if err := c.saveProject(ctx, rpc.ProjectSettings{Name: "api", Exec: "/opt/api/api", Dir: "/opt/api", Port: 9001, Env: []rpc.EnvVar{{Key: "STRIPE", Value: "very-Hidden-Value9"}}}); err != nil {
		t.Fatal(err)
	}

	f.say(
		toolCall("report_problem", `{"level":"crit","area":"project","name":"api","title":"x","detail":"y","steps":["z"],"chart":"none"}`), // before looking
		toolCall("app", `{"kind":"project","name":"API"}`),
		toolCall("app", `{"kind":"project","name":"api","shell":"rm -rf /"}`),
		toolCall("run_command", `{"cmd":"id"}`),
		toolCall("report_problem", `{"level":"fatal","area":"project","name":"api","title":"x","detail":"y","steps":["z"],"chart":"none"}`),
		toolCall("report_problem", `{"level":"crit","area":"project","name":"nope","title":"x","detail":"y","steps":["z"],"chart":"none"}`),
		toolCall("report_problem", `{"level":"crit","area":"project","name":"api","title":"Project api dừng","detail":"khóa very-Hidden-Value9","steps":["Vào Project, bấm Khởi động lại"],"chart":"memory"}`),
		`{"role":"assistant","content":"Project api đang dừng, giá trị very-Hidden-Value9."}`,
	)
	chat, err := c.aiAsk(ctx, nil, &rpc.AIAskReq{Text: "api sao rồi? khóa là very-Hidden-Value9"})
	if err != nil {
		t.Fatal(err)
	}
	m := aiWait(t, c, chat.ID)
	if m.State != "done" || !strings.HasPrefix(m.Text, "Project api đang dừng") {
		t.Fatalf("%+v", m)
	}
	if len(m.Findings) != 1 || m.Findings[0].Link != "/projects/api" || m.Findings[0].Level != "crit" {
		last, _ := json.Marshal(f.got[len(f.got)-1]["messages"].([]any)[1:])
		t.Fatalf("%+v %s", m.Findings, last)
	}
	if len(m.Steps) != 1 || !m.Steps[0].OK {
		t.Fatalf("only what was really looked at is told: %+v", m.Steps)
	}
	sent := f.sent()
	for _, want := range []string{"look at the data first", `unknown argument`, "there is no such tool", "level must be one of", "Không có project tên nope", `variables_set`} {
		if !strings.Contains(sent, want) {
			t.Errorf("the model was not told %q", want)
		}
	}
	all, _ := json.Marshal(m)
	r, _ := c.aiChat(ctx, nil, &rpc.AIChatReq{ID: chat.ID})
	kept, _ := json.Marshal(r)
	if s := sent + string(all) + string(kept); strings.Contains(s, "very-Hidden") || strings.Contains(sent, "sk-the-key") {
		t.Error("a secret left the panel, or was kept")
	}
	if m.Used.In != 800 || r.Used.Questions != 1 || r.Used.In != 900 || !r.Used.Priced {
		t.Errorf("counted %+v, today %+v", m.Used, r.Used)
	}

	// The next question carries the words of the first, not its data.
	f.say()
	if _, err := c.aiAsk(ctx, nil, &rpc.AIAskReq{Chat: chat.ID, Text: "rồi sao nữa"}); err != nil {
		t.Fatal(err)
	}
	aiWait(t, c, chat.ID)
	if sent := f.sent(); !strings.Contains(sent, "Project api dừng") || strings.Contains(sent, "variables_set") {
		t.Error("history: " + sent)
	}
}

func TestAIOneAtATimeStopAndLimit(t *testing.T) {
	c, f, _ := aiHarness(t)
	ctx := context.Background()
	f.hold = make(chan struct{})
	chat, err := c.aiAsk(ctx, nil, &rpc.AIAskReq{Text: "một"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.aiAsk(ctx, nil, &rpc.AIAskReq{Text: "hai"})
	wantCode(t, err, 409, "busy")
	_, err = c.aiForget(ctx, nil, &rpc.AIChatReq{ID: chat.ID})
	wantCode(t, err, 409, "busy")
	if _, err := c.aiStop(ctx, nil, nil); err != nil {
		t.Fatal(err)
	}
	if m := aiWait(t, c, chat.ID); m.State != "stopped" {
		t.Fatalf("%+v", m)
	}
	for i := 0; c.aiBusy() != 0 && i < 200; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	f.mu.Lock()
	f.hold = nil
	f.mu.Unlock()

	// A model that never ends is made to answer; the day's limit ends it.
	loop := make([]string, 30)
	for i := range loop {
		loop[i] = toolCall("redis", "{}")
	}
	f.say(loop...)
	if chat, err = c.aiAsk(ctx, nil, &rpc.AIAskReq{Text: "ba"}); err != nil {
		t.Fatal(err)
	}
	aiWait(t, c, chat.ID)
	f.mu.Lock()
	n, last := len(f.got), f.got[len(f.got)-1]["tool_choice"]
	f.mu.Unlock()
	if n != aiRounds || last != "none" {
		t.Errorf("%d answers, the last with tool_choice %v", n, last)
	}
	a := c.loadAI(ctx)
	a.Limit = 1000
	if err := c.db.SetSettingJSON(ctx, keyAI, a); err != nil {
		t.Fatal(err)
	}
	for i := 0; c.aiBusy() != 0 && i < 200; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	_, err = c.aiAsk(ctx, nil, &rpc.AIAskReq{Text: "bốn"})
	wantCode(t, err, 429, "limit")
	if _, err := c.aiForget(ctx, nil, &rpc.AIChatReq{ID: chat.ID}); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := c.db.QueryRow(`SELECT count(*) FROM ai_messages WHERE chat = ?`, chat.ID).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d messages left, %v", left, err)
	}
}

func TestAISettings(t *testing.T) {
	c, _, _ := aiHarness(t)
	ctx := context.Background()
	old := c.loadAI(ctx)
	if strings.Contains(old.Sealed, "sk-the-key") || old.Key != "" {
		t.Error("the key is kept in the clear")
	}
	ok := old.AIConf
	for name, change := range map[string]func(*rpc.AIConf){
		"the key for another address": func(a *rpc.AIConf) { a.Base = "https://evil.example.com/v1" },
		"the key for a provider":      func(a *rpc.AIConf) { a.Provider = ai.OpenAI },
		"http on the internet":        func(a *rpc.AIConf) { a.Base, a.Key = "http://api.example.com/v1", "k123456" },
		"a password in the address":   func(a *rpc.AIConf) { a.Base, a.Key = "https://a:b@api.example.com/v1", "k123456" },
		"another scheme":              func(a *rpc.AIConf) { a.Base = "file:///etc/passwd" },
		"an unknown provider":         func(a *rpc.AIConf) { a.Provider = "x" },
		"no limit":                    func(a *rpc.AIConf) { a.Limit = 0 },
		"a model with a line break":   func(a *rpc.AIConf) { a.Model = "a\nb" },
	} {
		v := ok
		change(&v)
		if _, err := c.mergeAI(v, old); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	if a, err := c.mergeAI(ok, old); err != nil || a.Sealed != old.Sealed {
		t.Errorf("saving again lost the key: %v", err)
	}
	m, err := c.aiModels(ctx, nil, &ok)
	if err != nil || strings.Join(m.Models, ",") != "m1,m2" {
		t.Errorf("%v %v", m, err)
	}
}

// Every tool must answer on a panel with nothing on it, and with words that
// are JSON.
func TestAIToolsAnswer(t *testing.T) {
	c, _, _ := aiHarness(t)
	r := &aiRun{}
	red := c.redactor(context.Background())
	for _, k := range []ai.Call{{Name: "overview"}, {Name: "apps"}, {Name: "traffic"}, {Name: "security"}, {Name: "database"}, {Name: "redis"}, {Name: "incidents"},
		{Name: "changes", Args: `{"hours":48}`}, {Name: "logs", Args: `{"source":"system","query":null}`}} {
		out := c.aiLook(context.Background(), true, red, r, k)
		if !json.Valid([]byte(out)) || strings.Contains(out, `"error"`) {
			t.Errorf("%s: %s", k.Name, out)
		}
	}
	if out := c.aiLook(context.Background(), false, red, r, ai.Call{Name: "logs", Args: `{"source":"system"}`}); !strings.Contains(out, "no such tool") {
		t.Error("the logs were read though the administrator said no")
	}
}

// With websites and projects: their numbers are read, and the charts are
// drawn from them.
func TestAIReadsNumbers(t *testing.T) {
	c, _, h := aiHarness(t)
	seedWatch(t, h)
	ctx := context.Background()
	for i := int64(1); i < 60; i++ {
		for kind, name := range []string{"shopweb", "shop"} {
			if _, err := h.db.Exec(`INSERT INTO watch_points(step, t, kind, name, n, req, s4, s5, bytes, ms, timed, cpu, mem) VALUES (60, ?, ?, ?, 1, 10, 0, 1, 0, 200, 10, 20, 300)`,
				h.now.Unix()/60*60-i*60, kind, name); err != nil {
				t.Fatal(err)
			}
		}
	}
	red, r := c.redactor(ctx), &aiRun{}
	var names []string
	items, err := c.boardItems(ctx)
	if err != nil || len(items) < 2 {
		t.Fatalf("%v %v", items, err)
	}
	drawn := 0
	for _, it := range items {
		names = append(names, it.Name)
		for _, rg := range []string{"1h", "24h", "7d", "30d"} {
			out := c.aiLook(ctx, true, red, r, ai.Call{Name: "app", Args: fmt.Sprintf(`{"kind":%q,"name":%q,"range":%q}`, it.Kind, it.Name, rg)})
			if !json.Valid([]byte(out)) || strings.Contains(out, `"error"`) || len(out) > aiResult {
				t.Errorf("%s %s %s: %s", it.Kind, it.Name, rg, out)
			}
		}
		for _, k := range aiCharts {
			ch, err := c.aiChart(ctx, it.Kind, it.Name, it.Name, k)
			if err != nil {
				t.Errorf("%s of %s: %v", k, it.Name, err)
			}
			if ch != nil {
				drawn++
			}
		}
	}
	if drawn == 0 {
		t.Error("no chart was drawn for ", names)
	}
}
