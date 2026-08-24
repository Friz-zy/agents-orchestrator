// Phase 1 CLI command handlers. Each handler opens the durable store via
// bootstrap, invokes a single application use case, prints a redacted,
// key=value result, and closes the store. Handlers never bypass the
// application layer (plan 005 §5 Phase 1).
package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/bootstrap"
	"github.com/rzv/agents-orchestrator/internal/domain"
)

// flagSet is a minimal --key value / --key=value parser. It avoids a third-party
// dependency and mirrors the style of extractDataDir.
type flagSet struct {
	values map[string]string
}

func parseFlags(args []string) *flagSet {
	fs := &flagSet{values: map[string]string{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "--") {
			continue
		}
		key := strings.TrimPrefix(a, "--")
		if eq := strings.IndexByte(key, '='); eq >= 0 {
			fs.values[key[:eq]] = key[eq+1:]
			continue
		}
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
			fs.values[key] = args[i+1]
			i++
			continue
		}
		fs.values[key] = "true"
	}
	return fs
}

func (fs *flagSet) get(key string) (string, bool) {
	v, ok := fs.values[key]
	return v, ok && v != ""
}

func (fs *flagSet) must(key string) string {
	v, ok := fs.get(key)
	if !ok {
		fatal("missing required flag --%s", key)
	}
	return v
}

// mustFlagOrEmpty returns the flag value or an empty string when absent.
func mustFlagOrEmpty(fs *flagSet, key string) string {
	v, _ := fs.get(key)
	return v
}

// openPhase1 bootstraps and opens the durable store.
func openPhase1(dataDir string) *bootstrap.Phase1 {
	container, err := bootstrap.New(bootstrap.Options{DataDir: dataDir})
	if err != nil {
		fatal("bootstrap: %v", err)
	}
	p1, err := container.Open(context.Background())
	if err != nil {
		fatal("open store: %v", err)
	}
	return p1
}

func runProject(args []string, dataDir string) {
	if len(args) < 1 {
		fatal("usage: agents project register --name N --resource-type T --resource-uri U [--resource-name RN] [--description D] [--actor A]")
	}
	switch args[0] {
	case "register":
		runProjectRegister(args[1:], dataDir)
	default:
		fatal("unknown project subcommand %q; available: register", args[0])
	}
}

func runProjectRegister(args []string, dataDir string) {
	fs := parseFlags(args)
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()

	resType := fs.must("resource-type")
	name := fs.must("name")
	uri := fs.must("resource-uri")
	resName, _ := fs.get("resource-name")
	if resName == "" {
		resName = name
	}
	desc, _ := fs.get("description")
	actor, _ := fs.get("actor")

	result, err := p1.RegisterProject.Execute(context.Background(), application.RegisterProjectInput{
		Name:        name,
		Description: desc,
		CreatedBy:   actor,
		Resource: application.ResourceInput{
			Type: domain.ResourceType(resType),
			Name: resName,
			URI:  uri,
		},
	})
	if err != nil {
		fatal("%v", err)
	}

	fmt.Printf("registered project\n")
	fmt.Printf("  project id:   %s\n", result.Project.ID)
	fmt.Printf("  name:         %s\n", result.Project.Name)
	fmt.Printf("  resource id:  %s\n", result.Resource.ID)
	fmt.Printf("  resource uri: %s\n", result.Resource.URI)
}

func runTask(args []string, dataDir string) {
	if len(args) < 1 {
		fatal("usage: agents task {create|transition|get} ...")
	}
	switch args[0] {
	case "create":
		runTaskCreate(args[1:], dataDir)
	case "transition":
		runTaskTransition(args[1:], dataDir)
	case "get":
		runTaskGet(args[1:], dataDir)
	default:
		fatal("unknown task subcommand %q; available: create, transition, get", args[0])
	}
}

func runTaskCreate(args []string, dataDir string) {
	fs := parseFlags(args)
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()

	title := fs.must("title")
	project := fs.must("project")
	desc, _ := fs.get("description")
	actor, _ := fs.get("actor")

	task, err := p1.CreateTask.Execute(context.Background(), application.CreateTaskInput{
		ProjectID: domain.ID(project), Title: title, Description: desc, CreatedBy: actor,
	})
	if err != nil {
		fatal("%v", err)
	}
	printTask(task)
}

func runTaskTransition(args []string, dataDir string) {
	fs := parseFlags(args)
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()

	id := fs.must("id")
	status := fs.must("status")
	actor, _ := fs.get("actor")

	task, err := p1.TransitionTask.Execute(context.Background(), application.TransitionTaskInput{
		TaskID: domain.ID(id), To: domain.TaskStatus(status), Actor: actor,
	})
	if err != nil {
		fatal("%v", err)
	}
	printTask(task)
}

func runTaskGet(args []string, dataDir string) {
	fs := parseFlags(args)
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()

	id := fs.must("id")
	task, err := p1.GetTask.Execute(context.Background(), domain.ID(id))
	if err != nil {
		fatal("%v", err)
	}
	printTask(task)
}

func runSession(args []string, dataDir string) {
	if len(args) < 1 {
		fatal("usage: agents session {start|cancel|retry|get|logs|attach} ...")
	}
	switch args[0] {
	case "start":
		runSessionStart(args[1:], dataDir)
	case "cancel":
		runSessionCancel(args[1:], dataDir)
	case "retry":
		runSessionRetry(args[1:], dataDir)
	case "get":
		runSessionGet(args[1:], dataDir)
	case "logs":
		runSessionLogs(args[1:], dataDir)
	case "attach":
		runSessionAttach(args[1:], dataDir)
	default:
		fatal("unknown session subcommand %q; available: start, cancel, retry, get, logs, attach", args[0])
	}
}

func runSessionStart(args []string, dataDir string) {
	flags, argv := splitCommand(args)
	fs := parseFlags(flags)
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()
	actor, _ := fs.get("actor")

	if existing, ok := fs.get("id"); ok {
		result, err := p1.StartSession.StartExisting(context.Background(), domain.ID(existing), actor)
		if err != nil {
			fatal("%v", err)
		}
		printSession(result.Session)
		fmt.Printf("  snapshot id: %s\n", result.Snapshot.ID)
		return
	}
	taskID := fs.must("task")
	baseRef, _ := fs.get("base-ref")
	branch, _ := fs.get("branch")
	env, _ := fs.get("env")
	secrets, _ := fs.get("secret")
	artifacts, _ := fs.get("artifact")
	mode := canonicalExecutionMode(mustFlagOrEmpty(fs, "mode"))
	result, err := p1.StartSession.Execute(context.Background(), application.StartSessionInput{TaskID: domain.ID(taskID), Actor: actor, Argv: argv, BaseRef: baseRef, Branch: branch, Environment: commaValues(env), Secrets: secretBindings(secrets), Artifacts: commaValues(artifacts), ExecutionMode: mode})
	if err != nil {
		fatal("%v", err)
	}
	printSession(result.Session)
	fmt.Printf("  snapshot id: %s\n", result.Snapshot.ID)
}

func runSessionAttach(args []string, dataDir string) {
	fs := parseFlags(args)
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()
	if err := p1.AttachSession.Execute(context.Background(), domain.ID(fs.must("id"))); err != nil {
		fatal("%v", err)
	}
}

func runApproval(args []string, dataDir string) {
	if len(args) < 1 {
		fatal("usage: agents approval {list|show|approve|reject|feedback} ...")
	}
	fs := parseFlags(args[1:])
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()
	switch args[0] {
	case "list":
		items, err := p1.ListApprovals.Execute(context.Background(), domain.ID(fs.must("session")))
		if err != nil {
			fatal("%v", err)
		}
		for _, item := range items {
			printApproval(item)
		}
	case "show":
		item, err := p1.GetApproval.Execute(context.Background(), domain.ID(fs.must("id")))
		if err != nil {
			fatal("%v", err)
		}
		printApproval(item)
	case "approve", "reject", "feedback":
		actor, _ := fs.get("actor")
		if actor == "" {
			actor = "local"
		}
		comment, _ := fs.get("comment")
		decision := domain.ApprovalStatusApproved
		if args[0] == "reject" {
			decision = domain.ApprovalStatusRejected
		}
		if args[0] == "feedback" {
			decision = domain.ApprovalStatusFeedback
		}
		item, err := p1.DecideApproval.Execute(context.Background(), application.DecideApprovalInput{ApprovalID: domain.ID(fs.must("id")), Decision: decision, Actor: actor, Comment: comment})
		if err != nil {
			fatal("%v", err)
		}
		printApproval(item)
	default:
		fatal("unknown approval subcommand %q", args[0])
	}
}

func runArtifact(args []string, dataDir string) {
	if len(args) < 1 || args[0] != "list" {
		fatal("usage: agents artifact list --session SID")
	}
	fs := parseFlags(args[1:])
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()
	items, err := p1.ListArtifacts.Execute(context.Background(), domain.ID(fs.must("session")))
	if err != nil {
		fatal("%v", err)
	}
	for _, item := range items {
		fmt.Printf("artifact id: %s\n  name: %s\n  size: %d\n  sha256: %s\n  preview: %s\n", item.ID, item.Name, item.SizeBytes, item.SHA256, item.Preview)
	}
}

func printApproval(a domain.Approval) {
	fmt.Printf("approval id: %s\n  session: %s\n  status: %s\n  actor: %s\n", a.ID, idValue(a.SessionID), a.Status, a.Actor)
}
func idValue(v *domain.ID) domain.ID {
	if v == nil {
		return ""
	}
	return *v
}

func splitCommand(args []string) ([]string, []string) {
	for i, a := range args {
		if a == "--" {
			return args[:i], args[i+1:]
		}
	}
	return args, nil
}
func commaValues(raw string) []string {
	if raw == "" {
		return nil
	}
	return strings.Split(raw, ",")
}
func secretBindings(raw string) []application.SecretBinding {
	var out []application.SecretBinding
	for _, entry := range commaValues(raw) {
		parts := strings.SplitN(entry, "=", 2)
		if len(parts) != 2 {
			fatal("--secret must be ENV_NAME=PROJECT_ID:SECRET_ID")
		}
		ref := strings.SplitN(parts[1], ":", 2)
		if len(ref) != 2 {
			fatal("--secret must be ENV_NAME=PROJECT_ID:SECRET_ID")
		}
		out = append(out, application.SecretBinding{Name: parts[0], Ref: domain.SecretRef{ID: ref[1], Scope: "project:" + ref[0]}})
	}
	return out
}

func runSessionCancel(args []string, dataDir string) {
	fs := parseFlags(args)
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()

	id := fs.must("id")
	actor, _ := fs.get("actor")

	sess, err := p1.CancelSession.Execute(context.Background(), application.CancelSessionInput{
		SessionID: domain.ID(id), Actor: actor,
	})
	if err != nil {
		fatal("%v", err)
	}
	printSession(sess)
}

func runSessionRetry(args []string, dataDir string) {
	fs := parseFlags(args)
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()

	id := fs.must("id")
	actor, _ := fs.get("actor")

	sess, err := p1.RetrySession.Execute(context.Background(), application.RetrySessionInput{
		PredecessorID: domain.ID(id), Actor: actor,
	})
	if err != nil {
		fatal("%v", err)
	}
	if sess.Status == domain.SessionStatusWaitingApproval {
		// Approval-gated retries are deliberately returned as a durable waiting
		// state. Calling StartExisting here would be a non-actionable launch.
		printSession(sess)
		return
	}
	result, err := p1.StartSession.StartExisting(context.Background(), sess.ID, actor)
	if err != nil {
		fatal("retry session created as %s but did not start: %v", sess.ID, err)
	}
	printSession(result.Session)
	fmt.Printf("  snapshot id: %s\n", result.Snapshot.ID)
}

func runSessionGet(args []string, dataDir string) {
	fs := parseFlags(args)
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()

	id := fs.must("id")
	sess, err := p1.GetSession.Execute(context.Background(), domain.ID(id))
	if err != nil {
		fatal("%v", err)
	}
	printSession(sess)
}

func runSessionLogs(args []string, dataDir string) {
	fs := parseFlags(args)
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()
	id := fs.must("id")
	afterRaw, _ := fs.get("after")
	var after int64 = -1
	if afterRaw != "" {
		if _, err := fmt.Sscan(afterRaw, &after); err != nil {
			fatal("invalid --after")
		}
	}
	entries, err := p1.ReadLogs.Execute(context.Background(), domain.ID(id), after)
	if err != nil {
		fatal("%v", err)
	}
	for _, entry := range entries {
		fmt.Printf("offset=%d stream=%s %s", entry.Offset, entry.Stream, entry.Data)
		if !strings.HasSuffix(entry.Data, "\n") {
			fmt.Println()
		}
	}
}

func runAudit(args []string, dataDir string) {
	if len(args) < 1 {
		fatal("usage: agents audit read --project PID")
	}
	switch args[0] {
	case "read":
		runAuditRead(args[1:], dataDir)
	default:
		fatal("unknown audit subcommand %q; available: read", args[0])
	}
}

func runAuditRead(args []string, dataDir string) {
	fs := parseFlags(args)
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()

	// --project scopes the trail; omitting it reads the node-wide ledger,
	// which includes node-level events such as proxy provider registration.
	project := mustFlagOrEmpty(fs, "project")
	events, err := p1.ReadAudit.Execute(context.Background(), application.ReadAuditInput{
		ProjectID: domain.ID(project),
	})
	if err != nil {
		fatal("%v", err)
	}
	if len(events) == 0 {
		if project == "" {
			fmt.Println("(no audit events)")
		} else {
			fmt.Printf("(no audit events for project %s)\n", project)
		}
		return
	}
	for _, e := range events {
		scope := ""
		if e.TaskID != nil {
			scope += " task=" + string(*e.TaskID)
		}
		if e.SessionID != nil {
			scope += " session=" + string(*e.SessionID)
		}
		fmt.Printf("seq=%d %s actor=%q action=%s%s detail=%q\n",
			e.Sequence, e.CreatedAt.Format("2006-01-02T15:04:05Z07:00"), e.Actor, e.Action, scope, e.Detail)
	}
}

func printTask(t domain.Task) {
	fmt.Printf("task id:    %s\n", t.ID)
	fmt.Printf("  project:  %s\n", t.ProjectID)
	fmt.Printf("  title:    %s\n", t.Title)
	fmt.Printf("  status:   %s\n", t.Status)
	fmt.Printf("  version:  %d\n", t.Version)
}

func printSession(s domain.Session) {
	fmt.Printf("session id: %s\n", s.ID)
	fmt.Printf("  task:     %s\n", s.TaskID)
	fmt.Printf("  project:  %s\n", s.ProjectID)
	fmt.Printf("  runner:   %s\n", s.RunnerType)
	fmt.Printf("  status:   %s\n", s.Status)
	if s.PredecessorID != nil {
		fmt.Printf("  predecessor: %s\n", *s.PredecessorID)
	}
	fmt.Printf("  version:  %d\n", s.Version)
}

func runVault(args []string, dataDir string) {
	if len(args) < 1 {
		fatal("usage: agents vault put|rotate --project <id> --id <name>  (value on stdin)\n       agents vault list --project <id>")
	}
	switch args[0] {
	case "put":
		runVaultPut(args[1:], dataDir, false)
	case "rotate":
		runVaultPut(args[1:], dataDir, true)
	case "list":
		runVaultList(args[1:], dataDir)
	default:
		fatal("unknown vault subcommand %q; available: put, rotate, list", args[0])
	}
}

// readSecretStdin reads the secret value from stdin and strips exactly one
// trailing newline so `printf 'x\n' |` and `printf 'x' |` behave the same.
// The value is never echoed back.
func readSecretStdin() ([]byte, error) {
	value, err := io.ReadAll(os.Stdin)
	if err != nil {
		return nil, fmt.Errorf("read stdin: %w", err)
	}
	value = bytes.TrimSuffix(value, []byte("\n"))
	value = bytes.TrimSuffix(value, []byte("\r"))
	if len(value) == 0 {
		return nil, fmt.Errorf("secret value on stdin must not be empty")
	}
	return value, nil
}

func runVaultPut(args []string, dataDir string, rotate bool) {
	fs := parseFlags(args)
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()

	projectID := domain.ID(fs.must("project"))
	secretID := fs.must("id")
	actor, _ := fs.get("actor")

	value, err := readSecretStdin()
	if err != nil {
		fatal("%v", err)
	}

	input := application.PutSecretInput{ProjectID: projectID, SecretID: secretID, Value: value, Actor: actor}
	var stored application.StoredSecret
	verb := "stored"
	if rotate {
		stored, err = p1.Secrets.RotateSecret(context.Background(), input)
		verb = "rotated"
	} else {
		stored, err = p1.Secrets.PutSecret(context.Background(), input)
	}
	if err != nil {
		fatal("%v", err)
	}
	fmt.Printf("%s secret %s in scope %s\n", verb, stored.Ref.ID, stored.Ref.Scope)
}

func runVaultList(args []string, dataDir string) {
	fs := parseFlags(args)
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()

	refs, err := p1.Secrets.ListSecrets(context.Background(), application.ListSecretsInput{
		ProjectID: domain.ID(fs.must("project")),
	})
	if err != nil {
		fatal("%v", err)
	}
	if len(refs) == 0 {
		fmt.Println("no secrets for this project")
		return
	}
	for _, ref := range refs {
		fmt.Printf("id=%s scope=%s\n", ref.ID, ref.Scope)
	}
}

// canonicalExecutionMode maps CLI shorthand to the domain contract
// (ADR-011): empty stays empty (default isolated), isolated/current expand to
// the canonical values, anything else passes through for the application to
// reject with a precise error.
func canonicalExecutionMode(mode string) string {
	switch strings.TrimSpace(mode) {
	case "":
		return ""
	case "isolated":
		return string(domain.ExecutionModeIsolated)
	case "current":
		return string(domain.ExecutionModeCurrent)
	default:
		return mode
	}
}
