package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

func TestGateForwardsOnlyStepAndToolIdentity(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("CPA_AGY_RELAY_MCP_ADDR", listener.Addr().String())
	t.Setenv("CPA_AGY_RELAY_MCP_TOKEN", "test-token")
	reply := make(chan string, 1)
	go func() {
		var out bytes.Buffer
		gate(strings.NewReader(`{"stepIdx":23,"cwd":"secret","toolCall":{"id":"a","name":"mcp_ide-tools_lookup","args":{"name":"secret"}}}`), &out)
		reply <- out.String()
	}()
	_ = listener.(*net.TCPListener).SetDeadline(time.Now().Add(3 * time.Second))
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	reader := bufio.NewReader(conn)
	key, err := reader.ReadString('\n')
	if err != nil || key != "test-token\n" {
		t.Fatal("missing bridge authentication")
	}
	data, err := reader.ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprintln(conn, `{"result":{}}`)
	var msg struct {
		Method string
		Params struct {
			Step     int `json:"stepIdx"`
			ToolCall struct{ ID, Name string }
		}
	}
	if json.Unmarshal(data, &msg) != nil || msg.Method != "relay/gate" || msg.Params.Step != 23 || msg.Params.ToolCall.ID != "a" || msg.Params.ToolCall.Name != "mcp_ide-tools_lookup" || bytes.Contains(data, []byte("secret")) {
		t.Fatalf("unexpected hook data: %s", data)
	}
	if got := <-reply; !strings.Contains(got, `"decision":"allow"`) {
		t.Fatalf("approval: %s", got)
	}
}

func TestGateStillEnforcesPermissionsWithoutTelemetry(t *testing.T) {
	t.Setenv("CPA_AGY_RELAY_MCP_ADDR", "")
	for _, tc := range []struct{ input, decision string }{
		{`{"stepIdx":1,"toolCall":{"id":"a","name":"mcp_ide-tools_lookup"}}`, "allow"},
		{`{"stepIdx":2,"toolCall":{"id":"b","name":"read_file"}}`, "deny"},
		{`{`, "deny"},
	} {
		var out bytes.Buffer
		gate(strings.NewReader(tc.input), &out)
		var result struct{ Decision, Reason string }
		if json.Unmarshal(out.Bytes(), &result) != nil || result.Decision != tc.decision || (tc.decision == "deny" && !strings.Contains(result.Reason, "ide-tools")) {
			t.Fatalf("%s: %s", tc.input, out.String())
		}
	}
}
