// Package tui implements the Bubble Tea operator dashboard (Phase 23): a
// read-mostly surface over the same application services the CLI uses —
// sessions, tasks, pending approvals, log tail and session cancel. No domain
// logic lives here; every mutation goes through an existing use case so
// audit/CAS semantics are inherited unchanged.
package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbletea"

	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/bootstrap"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

type tab int

const (
	tabSessions tab = iota
	tabTasks
	tabApprovals
)

type refreshMsg struct {
	sessions  []domain.Session
	tasks     []domain.Task
	approvals []domain.Approval
}

type logsMsg struct {
	key  string
	text string
}

type errMsg struct{ err error }

type model struct {
	p1        *bootstrap.Phase1
	ctx       context.Context
	tab       tab
	sessions  []domain.Session
	tasks     []domain.Task
	approvals []domain.Approval
	cursor    int
	logsKey   string
	logs      string
	status    string
}

func New(p1 *bootstrap.Phase1) *model {
	return &model{p1: p1, ctx: context.Background(), status: "ready"}
}

func (m *model) refresh() tea.Cmd {
	return func() tea.Msg {
		sessions, _ := m.p1.Store.ListRecentSessions(m.ctx, "", 50)
		tasks, _ := m.p1.Store.ListTasks(m.ctx, "", 50)
		apprs, _ := m.p1.Store.ListPendingApprovals(m.ctx, 50)
		return refreshMsg{sessions: sessions, tasks: tasks, approvals: apprs}
	}
}

func (m *model) loadLogs(id domain.ID) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, 5*time.Second)
		defer cancel()
		entries, err := m.p1.ReadLogs.Execute(ctx, id, -1)
		if err != nil {
			return errMsg{err}
		}
		var b strings.Builder
		for _, e := range entries {
			fmt.Fprintf(&b, "[%s] %s", e.Stream,
				strings.TrimRight(e.Data, "\n"))
			b.WriteString("\n")
		}
		return logsMsg{key: string(id), text: b.String()}
	}
}

func (m model) Init() tea.Cmd { return m.refresh() }

func (m model) items() int {
	switch m.tab {
	case tabTasks:
		return len(m.tasks)
	case tabApprovals:
		return len(m.approvals)
	default:
		return len(m.sessions)
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "r":
			return m, m.refresh()
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < m.items()-1 {
				m.cursor++
			}
		case "tab":
			m.tab = (m.tab + 1) % 3
			m.cursor = 0
			m.logs = ""
			return m, m.refresh()
		case "l", "enter":
			if m.tab == tabSessions && m.cursor < len(m.sessions) {
				id := m.sessions[m.cursor].ID
				m.logsKey = string(id)
				m.logs = "loading..."
				return m, m.loadLogs(id)
			}
		case "c":
			if m.tab == tabSessions && m.cursor < len(m.sessions) {
				target := m.sessions[m.cursor]
				_, err := m.p1.CancelSession.Execute(m.ctx,
					application.CancelSessionInput{SessionID: target.ID, Actor: "tui"})
				if err != nil {
					m.status = "cancel failed: " + err.Error()
				} else {
					m.status = "canceled " + string(target.ID)
				}
				return m, m.refresh()
			}
		case "a", "x":
			if m.tab == tabApprovals && m.cursor < len(m.approvals) {
				a := m.approvals[m.cursor]
				to := domain.ApprovalStatusApproved
				comment := "approved via tui"
				if msg.String() == "x" {
					to = domain.ApprovalStatusRejected
					comment = "rejected via tui"
				}
				now := time.Now()
				err := m.p1.Store.Atomic(m.ctx, func(tx ports.Tx) error {
					return tx.UpdateApproval(m.ctx, a.ID, to, "tui", comment, now)
				})
				if err != nil {
					m.status = "decision failed: " + err.Error()
				} else {
					m.status = string(to) + " " + string(a.ID)
				}
				return m, m.refresh()
			}
		}
	case refreshMsg:
		m.sessions, m.tasks, m.approvals =
			msg.sessions, msg.tasks, msg.approvals
		if n := m.items(); m.cursor > n-1 {
			m.cursor = n - 1
		}
		if m.cursor < 0 {
			m.cursor = 0
		}
	case logsMsg:
		if m.logsKey == msg.key {
			m.logs = msg.text
		}
	case errMsg:
		m.status = "error: " + msg.err.Error()
	}
	return m, nil
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s + strings.Repeat(" ", n-len(s))
	}
	return s[:n-1] + "…"
}

func (m model) body() string {
	var b strings.Builder
	cur := func(i int) string {
		if i == m.cursor {
			return ">"
		}
		return " "
	}
	switch m.tab {
	case tabTasks:
		b.WriteString("ID            STATUS    TITLE\n")
		for i, t := range m.tasks {
			fmt.Fprintf(&b, "%s %-12s %-8s %s\n", cur(i), t.ID, t.Status, t.Title)
		}
	case tabApprovals:
		b.WriteString("ID            SESSION       CREATED\n")
		for i, a := range m.approvals {
			sid := ""
			if a.SessionID != nil {
				sid = string(*a.SessionID)
			}
			fmt.Fprintf(&b, "%s %-12s %-12s %s\n", cur(i), a.ID, sid,
				a.CreatedAt.Format("15:04:05"))
		}
	default:
		b.WriteString("ID            TASK         STATUS      RUNNER\n")
		for i, s := range m.sessions {
			fmt.Fprintf(&b, "%s %-12s %-12s %-10s %s\n", cur(i), s.ID,
				trunc(string(s.TaskID), 12), s.Status, s.RunnerType)
		}
	}
	if m.logs != "" && m.tab == tabSessions {
		b.WriteString("\n--- last logs ---\n")
		lines := strings.Split(strings.TrimRight(m.logs, "\n"), "\n")
		if len(lines) > 20 {
			lines = lines[len(lines)-20:]
		}
		b.WriteString(strings.Join(lines, "\n"))
	}
	return b.String()
}

func (m model) footer() string {
	hints := map[tab]string{
		tabSessions:  "l/enter logs · c cancel · r refresh",
		tabTasks:     "r refresh",
		tabApprovals: "a approve · x reject · r refresh",
	}[m.tab]
	return hints + " · tab switch · q quit"
}

func (m model) View() string {
	tabs := []string{"[sessions]", "[tasks]", "[approvals]"}
	tabs[m.tab] = "*" + strings.Trim(tabs[m.tab], "[]") + "*"
	header := strings.Join(tabs, " ") + fmt.Sprintf("  cursor=%d %s",
		m.cursor, m.status)
	return header + "\n" + strings.Repeat("-", 46) + "\n" +
		m.body() + "\n" + m.footer()
}
