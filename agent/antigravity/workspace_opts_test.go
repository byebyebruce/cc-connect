package antigravity

import (
	"context"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/core"
)

// Follow the engine's snapshot -> workspace override -> factory path, then
// verify that a real ACP turn uses the project's 90-minute timeout.
func TestAntigravityWorkspaceAgent_PreservesTimeoutMins(t *testing.T) {
	project, err := New(map[string]any{
		"work_dir":         t.TempDir(),
		"cmd":              []string{os.Args[0], "-test.run=^TestAgyACPHelperProcess$", "--"},
		"env":              map[string]string{"CC_AGY_ACP_FIXTURE": "1", "WORKSPACE_TEST_VALUE": "a=b"},
		"model":            "fixture-model",
		"reasoning_effort": "high",
		"mode":             "plan",
		"timeout_mins":     int64(90),
	})
	if err != nil {
		t.Fatalf("New(project): %v", err)
	}
	if got := project.(*Agent).timeout; got != 90*time.Minute {
		t.Fatalf("project timeout = %v, want 90m", got)
	}

	snapshotter, ok := project.(core.WorkspaceAgentOptionSnapshotter)
	if !ok {
		t.Fatal("workspace reconstruction drops timeout_mins: agent does not implement core.WorkspaceAgentOptionSnapshotter")
	}
	opts := snapshotter.WorkspaceAgentOptions()
	workspace := t.TempDir()
	opts["work_dir"] = workspace
	rebuilt, err := core.CreateAgent(project.Name(), opts)
	if err != nil {
		t.Fatalf("CreateAgent(workspace): %v", err)
	}
	got := rebuilt.(*Agent)
	if got.timeout != 90*time.Minute {
		t.Fatalf("workspace timeout = %v, want 90m", got.timeout)
	}
	if got.workDir != workspace {
		t.Errorf("workDir = %q, want %q", got.workDir, workspace)
	}
	parent := project.(*Agent)
	if got.cmd != parent.cmd || !reflect.DeepEqual(got.cliExtraArgs, parent.cliExtraArgs) {
		t.Errorf("workspace command = %q %q, want %q %q", got.cmd, got.cliExtraArgs, parent.cmd, parent.cliExtraArgs)
	}
	if !reflect.DeepEqual(got.configEnv, parent.configEnv) {
		t.Errorf("workspace env = %q, want %q", got.configEnv, parent.configEnv)
	}
	if got.model != "fixture-model" || got.effort != "high" || got.mode != "plan" {
		t.Errorf("workspace model/effort/mode = %q/%q/%q", got.model, got.effort, got.mode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	session, err := got.StartSession(ctx, "")
	if err != nil {
		t.Fatalf("StartSession(workspace): %v", err)
	}
	defer func() { _ = session.Close() }()
	acp, ok := session.(*agyACPSession)
	if !ok {
		t.Fatalf("workspace session = %T, want *agyACPSession", session)
	}
	if err := session.Send("first", "", nil, nil); err != nil {
		t.Fatalf("Send: %v", err)
	}
	nextAgyACPEvent(t, session, core.EventToolUse)
	acp.stateMu.Lock()
	remaining := time.Until(acp.turnDeadline)
	acp.stateMu.Unlock()
	if remaining < 89*time.Minute || remaining > 90*time.Minute {
		t.Fatalf("workspace ACP turn deadline = %v, want about 90m", remaining)
	}
}

func TestAntigravityWorkspaceAgentOptions_OmitsDefaultsAndRuntimeState(t *testing.T) {
	a := &Agent{
		cmd: "agy", mode: "default", workDir: t.TempDir(),
		sessionEnv: []string{"SESSION_ONLY=1"},
		providers:  []core.ProviderConfig{{Name: "provider", APIKey: "test-key"}},
	}
	opts := a.WorkspaceAgentOptions()
	for _, key := range []string{"work_dir", "timeout_mins", "model", "reasoning_effort", "env", "providers", "session_env"} {
		if value, ok := opts[key]; ok {
			t.Errorf("opts[%q] should be omitted, got %v", key, value)
		}
	}
}

func TestAntigravityWorkspaceAgentOptions_DoesNotAliasAgentState(t *testing.T) {
	a := &Agent{
		cmd: "agy", cliExtraArgs: []string{"--profile", "project"},
		configEnv: []string{"WORKSPACE_TEST_VALUE=a=b"},
	}
	opts := a.WorkspaceAgentOptions()
	opts["cmd"].([]string)[1] = "--changed"
	opts["env"].(map[string]string)["WORKSPACE_TEST_VALUE"] = "changed"

	if a.cliExtraArgs[0] != "--profile" || a.configEnv[0] != "WORKSPACE_TEST_VALUE=a=b" {
		t.Fatalf("snapshot mutation changed agent: args=%q env=%q", a.cliExtraArgs, a.configEnv)
	}
	if fresh := a.WorkspaceAgentOptions(); !reflect.DeepEqual(fresh["env"], map[string]string{"WORKSPACE_TEST_VALUE": "a=b"}) {
		t.Fatalf("snapshot mutation leaked into subsequent snapshot: %v", fresh["env"])
	}
}
