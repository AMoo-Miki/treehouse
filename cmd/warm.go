package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/kunchenguid/treehouse/internal/config"
	"github.com/kunchenguid/treehouse/internal/pool"
	"github.com/kunchenguid/treehouse/internal/vcs"
)

var (
	warmCount   int
	warmNoFetch bool
)

var warmCmd = &cobra.Command{
	Use:   "warm",
	Short: "Pre-create reusable worktrees up to a target pool size",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		repoRoot, err := vcs.FindRepoRoot()
		if err != nil {
			return fmt.Errorf("not in a git or jj repository: %w", err)
		}
		repoRoot, err = vcs.FindMainRepoRoot()
		if err != nil {
			return fmt.Errorf("not in a git or jj repository: %w", err)
		}

		cfg, err := config.Load(repoRoot)
		if err != nil {
			return fmt.Errorf("failed to load config: %w", err)
		}
		poolDir, err := config.ResolvePoolDir(repoRoot, config.ResolveRoot(rootFlag, cfg))
		if err != nil {
			return fmt.Errorf("failed to resolve pool directory: %w", err)
		}
		if err := config.EnsureExcluded(filepath.Dir(poolDir)); err != nil {
			fmt.Fprintf(os.Stderr, "warning: failed to update git exclude: %v\n", err)
		}

		created, err := pool.Warm(repoRoot, poolDir, cfg.MaxTrees, warmCount, cfg.Hooks.PostCreate, pool.AcquireOptions{
			SkipFetch: warmNoFetch,
		})
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "🌳 Pool is warm at %d worktrees (%d created).\n", warmCount, len(created))
		return nil
	},
}

func init() {
	warmCmd.Flags().IntVar(&warmCount, "count", 5, "Ensure the pool contains at least this many managed worktrees")
	warmCmd.Flags().BoolVar(&warmNoFetch, "no-fetch", false, "Skip fetching origin while creating worktrees")
	rootCmd.AddCommand(warmCmd)
}
