package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/kunchenguid/treehouse/internal/config"
	"github.com/kunchenguid/treehouse/internal/pool"
	"github.com/kunchenguid/treehouse/internal/ui"
	"github.com/kunchenguid/treehouse/internal/vcs"
)

var (
	returnForce         bool
	returnIfLeaseID     string
	returnIfLeaseHolder string
	returnIfHead        string
	returnIfClean       bool
)

var (
	errReturnWorktreeUnmanaged = errors.New("return worktree unmanaged")
	errReturnAborted           = errors.New("return aborted")
)

var returnCmd = &cobra.Command{
	Use:   "return [path]",
	Short: "Terminate lingering processes and return a worktree",
	RunE: func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("if-lease-id") && returnIfLeaseID == "" {
			return fmt.Errorf("--if-lease-id cannot be empty")
		}
		if cmd.Flags().Changed("if-head") {
			if returnIfHead == "" {
				return fmt.Errorf("--if-head cannot be empty")
			}
			if !cmd.Flags().Changed("if-lease-id") {
				return fmt.Errorf("--if-head requires --if-lease-id")
			}
		}
		if returnIfClean {
			if !cmd.Flags().Changed("if-lease-id") {
				return fmt.Errorf("--if-clean requires --if-lease-id")
			}
			if !cmd.Flags().Changed("if-head") {
				return fmt.Errorf("--if-clean requires --if-head")
			}
		}

		wtPath, err := resolveWorktreePath(args)
		if err != nil {
			return err
		}

		poolDir, err := resolveReturnPoolDir(wtPath, len(args) > 0)
		if err != nil {
			if errors.Is(err, errReturnWorktreeUnmanaged) {
				return fmt.Errorf("worktree %s is not managed by treehouse", wtPath)
			}
			return err
		}

		conditional := cmd.Flags().Changed("if-lease-id") ||
			cmd.Flags().Changed("if-lease-holder") ||
			cmd.Flags().Changed("if-head")
		if conditional {
			preconditions := pool.ReleasePreconditions{}
			if cmd.Flags().Changed("if-lease-id") {
				preconditions.ExpectedLeaseID = &returnIfLeaseID
			}
			if cmd.Flags().Changed("if-lease-holder") {
				preconditions.ExpectedLeaseHolder = &returnIfLeaseHolder
			}
			if cmd.Flags().Changed("if-head") {
				preconditions.ExpectedHead = &returnIfHead
			}
			preconditions.RequireClean = returnIfClean
			err = pool.ValidateReleasePreconditions(poolDir, wtPath, preconditions)
			if err == nil {
				err = confirmWorktreeReturn(wtPath)
			}
			if err == nil {
				err = pool.ReleaseConditional(poolDir, wtPath, preconditions, func() error {
					return finalizeWorktreeReturn(wtPath)
				})
			}
		} else {
			err = confirmWorktreeReturn(wtPath)
			if err == nil {
				err = pool.ReleaseConditional(poolDir, wtPath, pool.ReleasePreconditions{}, func() error {
					return finalizeWorktreeReturn(wtPath)
				})
			}
		}
		if errors.Is(err, errReturnAborted) {
			fmt.Fprintln(os.Stderr, "🌳 Aborted.")
			return nil
		}
		if err != nil {
			return fmt.Errorf("failed to return worktree: %w", err)
		}

		fmt.Fprintln(os.Stderr, "🌳 Worktree returned to pool.")
		return nil
	},
}

func init() {
	returnCmd.Flags().BoolVar(&returnForce, "force", false, "Clean, reset, and return without prompting")
	returnCmd.Flags().StringVar(&returnIfLeaseID, "if-lease-id", "", "Return only if the current lease has this identity")
	returnCmd.Flags().StringVar(&returnIfLeaseHolder, "if-lease-holder", "", "Return only if the current lease has this holder")
	returnCmd.Flags().StringVar(&returnIfHead, "if-head", "", "Return only if the worktree still has this exact commit (requires --if-lease-id)")
	returnCmd.Flags().BoolVar(&returnIfClean, "if-clean", false, "Return only if the worktree holds no uncommitted work (requires --if-lease-id and --if-head)")
	rootCmd.AddCommand(returnCmd)
}

func confirmWorktreeReturn(wtPath string) error {
	// --if-clean turns a dirty worktree into a refusal, so there is nothing to
	// confirm: the prompt would only invite a "yes" the release still rejects.
	if !returnForce && !returnIfClean {
		dirty, _ := vcs.IsDirty(wtPath)
		if dirty {
			ok, err := ui.Confirm("Worktree has uncommitted changes. Clean and return?", true)
			if err != nil || !ok {
				return errReturnAborted
			}
		}
	}
	return nil
}

func finalizeWorktreeReturn(wtPath string) error {
	// A markerless slot must never be detached: dispatch on such a path falls
	// back to the configured backend, which in an in-project pool would detach
	// the HEAD of the repository ENCLOSING the pool.
	if !returnForce && vcs.WorktreeBackendName(wtPath) != "" {
		if err := vcs.DetachWorktree(wtPath); err != nil {
			return fmt.Errorf("failed to detach worktree HEAD: %w", err)
		}
	}

	return killLingeringProcesses(wtPath)
}

func resolveWorktreePath(args []string) (string, error) {
	if len(args) > 0 {
		return filepath.Abs(args[0])
	}
	if env := os.Getenv("TREEHOUSE_DIR"); env != "" {
		return filepath.Abs(env)
	}
	return os.Getwd()
}

func resolveReturnPoolDir(wtPath string, explicitPath bool) (string, error) {
	pathPoolDir := filepath.Dir(filepath.Dir(wtPath))
	entry, err := pool.FindByPath(pathPoolDir, wtPath)
	if err != nil {
		return "", err
	}
	if entry != nil {
		return pathPoolDir, nil
	}

	var repoRoot string
	if explicitPath {
		repoRoot, err = vcs.FindMainRepoRootFrom(wtPath)
	} else {
		repoRoot, err = vcs.FindMainRepoRoot()
	}
	if err != nil {
		if explicitPath {
			return "", errReturnWorktreeUnmanaged
		}
		return "", fmt.Errorf("not in a git or jj repository: %w", err)
	}

	cfg, err := config.Load(repoRoot)
	if err != nil {
		return "", fmt.Errorf("failed to load config: %w", err)
	}

	fallbackPoolDir, err := config.ResolvePoolDir(repoRoot, config.ResolveRoot(rootFlag, cfg))
	if err != nil {
		return "", err
	}

	entry, err = pool.FindByPath(fallbackPoolDir, wtPath)
	if err != nil {
		return "", err
	}
	if entry == nil {
		return "", errReturnWorktreeUnmanaged
	}
	return fallbackPoolDir, nil
}
