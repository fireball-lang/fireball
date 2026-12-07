package main

import (
	"errors"
	"fireball/cfg"
	"fireball/core"
	"fireball/project"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/spf13/cobra"
)

func getRunCmd() *cobra.Command {
	var profileName string

	cmd := &cobra.Command{
		Use:   "run",
		Short: "Builds and runs a project",
		RunE: runE(func(cmd *cobra.Command, args []string) error {
			start := time.Now()

			// Parse
			proj, ctx, projMap, err := parseProject(cfg.GetHost(), &start)
			if err != nil {
				return err
			}

			if proj == nil {
				return &exitCodeError{code: 1}
			}

			if proj.Config.Kind != project.Executable {
				return fmt.Errorf("can only run 'executable' projects, not '%s'", proj.Config.Kind)
			}

			// Build
			exePath, err := buildProject(proj, ctx, projMap, profileName, start, normalEntrypointProvider)
			fmt.Println()

			if err != nil {
				return err
			}

			// Run
			return runProgram(exePath)
		}),
	}

	cmd.Flags().StringVarP(&profileName, "profile", "p", "debug", "profile to build the project with")

	return cmd
}

func runProgram(path string) error {
	defer core.Scope()()

	exeCmd := exec.Command(path)

	exeCmd.Stdin = os.Stdin
	exeCmd.Stdout = os.Stdout
	exeCmd.Stderr = os.Stderr

	err := exeCmd.Run()
	if err == nil {
		return nil
	}

	if _, ok := errors.AsType[*exec.ExitError](err); !ok {
		return fmt.Errorf("failed to run executable: %w", err)
	}

	code := exeCmd.ProcessState.ExitCode()
	if code < 0 {
		// Killed by a signal
		code = 1
	}

	return &exitCodeError{code: code}
}
