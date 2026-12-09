package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/qwexvf/apm/internal/ref"
)

func scaffoldCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "scaffold",
		Short: "Scaffold a new artifact (skill, ...)",
	}
	c.AddCommand(scaffoldSkillCmd())
	return c
}

func scaffoldSkillCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "skill <name>",
		Short: "Scaffold a new SKILL.md under ./skills/<name>/",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if err := ref.Segment("skill name", name); err != nil {
				return err
			}

			base, err := os.Getwd()
			if err != nil {
				return err
			}
			dir := filepath.Join(base, "skills", name)
			if _, err := os.Stat(dir); err == nil {
				return fmt.Errorf("%s already exists", dir)
			}
			if err := os.MkdirAll(dir, 0755); err != nil {
				return err
			}

			file := filepath.Join(dir, "SKILL.md")
			body := fmt.Sprintf(skillTemplate, name)
			if err := os.WriteFile(file, []byte(body), 0644); err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "created %s\n", file)
			fmt.Fprintln(out, "next: edit the frontmatter description, then commit + push,")
			fmt.Fprintf(out, "      then: apm add %s@<owner>/<repo>:skills/%s\n", name, name)
			return nil
		},
	}
}

const skillTemplate = `---
name: %s
description: One-line summary of what this skill does and when it triggers.
---

# %[1]s

Describe the skill's behavior here. Keep instructions focused on what the
model should do when this skill is loaded.
`
