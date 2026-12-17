package agentkit

import _ "embed"

const (
	// RuleFileName is the standard filename for always-on rules.
	RuleFileName = "bakguard-backup-discipline.md"
	// CursorRuleFileName is the filename for Cursor MDC rules.
	CursorRuleFileName = "bakguard-backup-discipline.mdc"
	// SkillDirName is the directory name under skills/ for BakGuard.
	SkillDirName = "bakguard"
	// SkillFileName is the skill markdown filename.
	SkillFileName = "SKILL.md"
	// OMPExtensionFileName is the Oh My Pi (OMP) tool_call guardrail extension filename.
	OMPExtensionFileName = "bakguard-guardrail.ts"
)

//go:embed assets/bakguard-backup-discipline.md
var RuleMarkdown string

//go:embed assets/SKILL.md
var SkillMarkdown string

// CursorRuleMarkdown returns RuleMarkdown prefixed with Cursor MDC alwaysApply frontmatter.
func CursorRuleMarkdown() string {
	return "---\ndescription: BakGuard engineering backup discipline\nalwaysApply: true\n---\n\n" + RuleMarkdown
}

// OMPRuleMarkdown returns RuleMarkdown prefixed with Oh My Pi (OMP) alwaysApply frontmatter.
func OMPRuleMarkdown() string {
	return "---\ndescription: BakGuard engineering backup discipline\nalwaysApply: true\n---\n\n" + RuleMarkdown
}
