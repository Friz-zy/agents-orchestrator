package runner

import "strings"

type TemplateVars struct {
	TaskID       string
	Title        string
	Type         string
	Priority     string
	Role         string
	WorktreePath string
	Branch       string
	TaskFile     string
	PromptFile   string
	LogFile      string
	SessionID    string
}

func RenderTemplate(input string, vars TemplateVars) string {
	replacer := strings.NewReplacer(
		"{{task_id}}", vars.TaskID,
		"{{title}}", vars.Title,
		"{{type}}", vars.Type,
		"{{priority}}", vars.Priority,
		"{{role}}", vars.Role,
		"{{worktree_path}}", vars.WorktreePath,
		"{{branch}}", vars.Branch,
		"{{task_file}}", vars.TaskFile,
		"{{prompt_file}}", vars.PromptFile,
		"{{log_file}}", vars.LogFile,
		"{{session_id}}", vars.SessionID,
	)
	return replacer.Replace(input)
}
