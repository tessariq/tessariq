package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/spf13/cobra"
	"github.com/tessariq/tessariq/internal/adapter"
	"github.com/tessariq/tessariq/internal/adapter/opencode"
	"github.com/tessariq/tessariq/internal/authmount"
	"github.com/tessariq/tessariq/internal/container"
	"github.com/tessariq/tessariq/internal/git"
	"github.com/tessariq/tessariq/internal/prereq"
	"github.com/tessariq/tessariq/internal/proxy"
	"github.com/tessariq/tessariq/internal/run"
	"github.com/tessariq/tessariq/internal/runner"
	"github.com/tessariq/tessariq/internal/tmux"
	"github.com/tessariq/tessariq/internal/workspace"
)

// proxyTeardownTimeout bounds proxy topology teardown. Teardown runs on a
// context derived from Background so a cancelled command context (Ctrl+C,
// parent timeout) still allows the topology to be dismantled — but without a
// bound, a hung docker daemon or socket stall would pin the CLI indefinitely
// on exactly the path a user reaches for when they want out.
//
// The budget is double runner.cleanupTimeout, which bounds container cleanup
// the same way, because it is shared by three sequential docker operations
// rather than one: extracting the Squid access log (up to maxSquidLogBytes
// over docker exec), docker rm of the Squid container, and docker network rm.
// Sizing it like the single-operation bound would let slow log extraction
// starve the two cleanup steps that actually prevent leaks.
const proxyTeardownTimeout = 60 * time.Second

// teardownProxyTopology runs td on a Background-derived context bounded by
// proxyTeardownTimeout, reporting any failure as a warning on w. Teardown is
// best-effort: the run's terminal state and evidence are already settled by
// the time it runs, so a failure here must not change the exit path.
func teardownProxyTopology(w io.Writer, td func(context.Context) error) {
	teardownProxyTopologyWithTimeout(w, proxyTeardownTimeout, td)
}

// teardownProxyTopologyWithTimeout is teardownProxyTopology with an explicit
// bound, so tests can exercise the deadline path without waiting a minute.
func teardownProxyTopologyWithTimeout(w io.Writer, timeout time.Duration, td func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := td(ctx); err != nil {
		fmt.Fprintf(w, "warning: proxy topology teardown: %s\n", err)
	}
}

type runOutput struct {
	RunID         string
	EvidencePath  string
	WorkspacePath string
	ContainerName string
}

func printRunOutput(w io.Writer, out runOutput, attached bool) {
	fmt.Fprintf(w, "run_id: %s\n", out.RunID)
	fmt.Fprintf(w, "evidence_path: %s\n", out.EvidencePath)
	fmt.Fprintf(w, "workspace_path: %s\n", out.WorkspacePath)
	fmt.Fprintf(w, "container_name: %s\n", out.ContainerName)
	if !attached {
		fmt.Fprintf(w, "attach: tessariq attach %s\n", out.RunID)
	}
	fmt.Fprintf(w, "promote: tessariq promote %s\n", out.RunID)
}

func printNonSuccessOutput(w io.Writer, state runner.State, out runOutput, cause error) {
	fmt.Fprintf(w, "run_id: %s\n", out.RunID)
	fmt.Fprintf(w, "state: %s\n", state)
	fmt.Fprintf(w, "evidence_path: %s\n", out.EvidencePath)
	if cause != nil {
		fmt.Fprintf(w, "cleanup_error: %s\n", cause)
	}
}

// printFailureOutput prints the minimum evidence locator fields for a
// post-bootstrap failure so users can inspect logs and artifacts.
func printFailureOutput(w io.Writer, runID, evidencePath string) {
	fmt.Fprintf(w, "run_id: %s\n", runID)
	fmt.Fprintf(w, "evidence_path: %s\n", evidencePath)
}

func newRunCmd() *cobra.Command {
	cfg := run.DefaultConfig()

	cmd := &cobra.Command{
		Use:   "run <task-path>",
		Short: "Run a coding agent against a task file",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) (retErr error) {
			cfg.TaskPath = args[0]

			checker := prereq.NewChecker()
			if err := checker.CheckCommand("run"); err != nil {
				return err
			}

			if err := checker.CheckDockerDaemon(cmd.Context()); err != nil {
				return err
			}

			root, err := repoRoot(cmd)
			if err != nil {
				return err
			}

			if err := run.ValidateTaskPath(root, cfg.TaskPath); err != nil {
				return err
			}

			if err := cfg.Validate(); err != nil {
				return err
			}

			if err := git.IsClean(cmd.Context(), root); err != nil {
				return err
			}

			absTaskPath := filepath.Join(root, cfg.TaskPath)
			content, err := os.ReadFile(absTaskPath)
			if err != nil {
				return fmt.Errorf("read task file: %w", err)
			}

			taskTitle := run.ExtractTaskTitle(content, cfg.TaskPath)

			baseSHA, err := git.HeadSHA(cmd.Context(), root)
			if err != nil {
				return err
			}

			homeDir, err := os.UserHomeDir()
			if err != nil {
				return fmt.Errorf("resolve home directory: %w", err)
			}

			resolvedEgress := run.ResolveEgressMode(cfg.ResolveEgress())

			allowlistResult, err := resolveRunAllowlist(cfg, homeDir, resolvedEgress)
			if err != nil {
				return err
			}

			runID, evidenceDir, err := run.BootstrapManifest(root, cfg, taskTitle, baseSHA, allowlistResult.Source, time.Now())
			if err != nil {
				return err
			}
			recordRunID(cmd.Context(), runID)

			// Print failure details for any post-bootstrap error so users
			// can locate evidence artifacts for debugging.
			defer func() {
				if retErr != nil {
					var termErr *runner.TerminalStateError
					if errors.As(retErr, &termErr) {
						return
					}
					printFailureOutput(cmd.OutOrStdout(), runID, evidenceDir)
				}
			}()

			if err := run.CopyTaskFile(root, cfg.TaskPath, evidenceDir, content); err != nil {
				return err
			}

			// Set up proxy topology in proxy mode.
			var proxyEnv *proxy.ProxyEnv
			teardownProxy := func() {}
			if resolvedEgress == "proxy" {
				topo := &proxy.Topology{
					RunID:           runID,
					EvidenceDir:     evidenceDir,
					Destinations:    allowlistResult.Destinations,
					AllowlistSource: allowlistResult.Source,
				}
				proxyEnv, err = topo.Setup(cmd.Context())
				if err != nil {
					return fmt.Errorf("proxy topology setup: %w", err)
				}
				// Teardown extracts the egress telemetry, so it must also run on
				// error paths. Once it has fully succeeded it latches, so the
				// explicit call after the run completes turns this into a
				// no-op; a first attempt that failed or hit
				// proxyTeardownTimeout stays retryable and is retried here.
				teardownProxy = func() {
					teardownProxyTopology(cmd.ErrOrStderr(), topo.Teardown)
				}
				defer teardownProxy()
			}

			authResult, err := authmount.Discover(cfg.Agent, homeDir, runtime.GOOS, authmount.FileExists)
			if err != nil {
				return err
			}

			// Discover optional state files (e.g. model preferences) and
			// merge them with auth mounts — both are file-level read-only
			// mounts that need writable parent directories via tmpfs.
			allAuthMounts := authResult.Mounts
			stateResult, stateErr := authmount.DiscoverState(cfg.Agent, homeDir, authmount.FileExists)
			if stateErr != nil {
				return fmt.Errorf("discover agent state: %w", stateErr)
			}
			if stateResult.Status == "mounted" {
				allAuthMounts = append(allAuthMounts, stateResult.Mounts...)
			}

			agentConfigMount := "disabled"
			agentConfigMountStatus := "disabled"
			var containerEnvVars map[string]string

			var configMounts []authmount.MountSpec
			if cfg.MountAgentConfig {
				agentConfigMount = "enabled"
				configResult, configErr := authmount.DiscoverConfigDirs(cfg.Agent, homeDir, authmount.DirExists, authmount.DirReadable)
				if configErr != nil {
					return fmt.Errorf("discover agent config dirs: %w", configErr)
				}
				agentConfigMountStatus = configResult.Status

				if configResult.Status == "mounted" {
					containerEnvVars = configResult.EnvVars
					configMounts = configResult.Mounts
				} else if warning := optionalConfigWarning(configResult.Status, cfg.Agent, configResult.ConfigDir); warning != "" {
					fmt.Fprintln(cmd.ErrOrStderr(), warning)
				}
			}

			// Enforce the v0.1.0 read-only host mount contract for every
			// discovered spec before building any container config. An
			// adapter that returns a writable spec fails fast here rather
			// than silently leaking a container-to-host persistence path.
			if err := authmount.ValidateContract(allAuthMounts); err != nil {
				return err
			}
			if err := authmount.ValidateContract(configMounts); err != nil {
				return err
			}

			// Create agent config early for image probe and auto-update.
			agent, err := adapter.NewAgent(cfg, string(content), containerEnvVars)
			if err != nil {
				return fmt.Errorf("create agent config: %w", err)
			}

			if err := container.ProbeImageBinaries(cmd.Context(), agent.Image(),
				requiredImageBinaries(cfg, agent.BinaryName())...); err != nil {
				return fmt.Errorf("agent %s: %w", agent.Name(), err)
			}

			runtimeIdentity, err := container.ProbeRuntimeIdentity(cmd.Context(), agent.Image(), container.TessariqUser)
			if err != nil {
				return fmt.Errorf("agent %s: %w", agent.Name(), err)
			}

			wsPath, err := workspace.Provision(cmd.Context(), homeDir, root, runID, evidenceDir, baseSHA, runtimeIdentity)
			if err != nil {
				return err
			}
			cleanupWorktree := true
			defer func() {
				if cleanupWorktree {
					if cErr := workspace.Cleanup(context.Background(), homeDir, root, wsPath); cErr != nil {
						fmt.Fprintf(cmd.ErrOrStderr(), "warning: worktree cleanup: %s\n", cErr)
					}
				}
			}()

			// Materialize the disposable per-run runtime-state layer. Any
			// spec with SeedIntoRuntime=true (e.g. Claude Code's
			// .claude.json) is substituted with a scratch file under
			// ~/.tessariq/runtime-state/<run_id>/ so writes from inside the
			// container never reach live host auth/state/config paths.
			runtimeStateRoot := filepath.Join(homeDir, ".tessariq", "runtime-state", runID)
			authMountCount := len(allAuthMounts)
			runtimeState, err := adapter.PrepareAndHardenRuntimeState(cmd.Context(), runtimeStateRoot, allAuthMounts, runtimeIdentity)
			if err != nil {
				return fmt.Errorf("prepare runtime state: %w", err)
			}
			defer func() {
				if cleanupErr := runtimeState.Cleanup(); cleanupErr != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "warning: runtime-state cleanup: %s\n", cleanupErr)
				}
			}()
			effectiveAuthMounts := runtimeState.EffectiveMounts

			// Agent auto-update via init container.
			var updateResult adapter.UpdateResult
			if !cfg.NoUpdateAgent {
				updateCmd := agent.UpdateCommand("/cache")
				if updateCmd != nil {
					cacheDir := filepath.Join(homeDir, ".tessariq", "agent-cache", agent.Name())
					if mkErr := os.MkdirAll(cacheDir, 0o755); mkErr != nil {
						return fmt.Errorf("create agent cache directory: %w", mkErr)
					}

					fmt.Fprintf(cmd.ErrOrStderr(), "Updating %s agent...", agent.Name())

					initResult := container.RunInitContainer(cmd.Context(), container.InitConfig{
						Image:         agent.Image(),
						Command:       updateCmd,
						VersionCmd:    agent.VersionCommand(),
						CacheHostPath: cacheDir,
						AgentName:     agent.Name(),
						Timeout:       120 * time.Second,
					})

					updateResult = adapter.UpdateResult{
						Attempted:     true,
						Success:       initResult.Success,
						CachedVersion: initResult.CachedVersion,
						BakedVersion:  initResult.BakedVersion,
						ElapsedMs:     initResult.ElapsedMs,
						Error:         initResult.Error,
						CacheHostPath: cacheDir,
					}

					if initResult.Success {
						fmt.Fprintf(cmd.ErrOrStderr(), " done (%s -> %s, %.1fs)\n",
							initResult.BakedVersion, initResult.CachedVersion,
							float64(initResult.ElapsedMs)/1000)
					} else {
						fmt.Fprintf(cmd.ErrOrStderr(), " failed (using baked version %s)\n", initResult.BakedVersion)
						fmt.Fprintf(cmd.ErrOrStderr(), "warning: agent update failed: %s\n", initResult.Error)
					}
				}
			}

			agentProc, err := adapter.NewProcess(cfg, string(content), runID, wsPath, evidenceDir,
				effectiveAuthMounts, configMounts,
				authmount.AuthMountModeReadOnly, authMountCount,
				agentConfigMount, agentConfigMountStatus, containerEnvVars, proxyEnv, resolvedEgress, updateResult)
			if err != nil {
				return fmt.Errorf("create agent process: %w", err)
			}

			if err := adapter.WriteAgentInfo(evidenceDir, agentProc.AgentInfo); err != nil {
				return fmt.Errorf("write agent info: %w", err)
			}

			if err := adapter.WriteRuntimeInfo(evidenceDir, agentProc.RuntimeInfo); err != nil {
				return fmt.Errorf("write runtime info: %w", err)
			}

			containerName := run.ContainerName(runID)
			sessionName := run.SessionName(runID)
			appendRunningIndexEntry(cmd.ErrOrStderr(), root, evidenceDir)

			printInteractiveNote(cmd.ErrOrStderr(), cfg.Interactive, cfg.Attach, sessionName)

			r := &runner.Runner{
				RunID:         runID,
				EvidenceDir:   evidenceDir,
				RepoRoot:      root,
				Config:        cfg,
				Process:       agentProc.Process,
				Session:       &tmux.Starter{},
				SessionName:   sessionName,
				ContainerName: containerName,
				DiffArtifactWriter: func(ctx context.Context, evDir string) error {
					return runner.WriteDiffArtifacts(ctx, evDir, wsPath, baseSHA)
				},
			}

			var runErr error
			if cfg.Attach {
				runErr = runWithAttach(cmd.Context(), r, sessionName, attachSessionFn)
			} else {
				runErr = r.Run(cmd.Context())
			}

			// Append index entry after run completes (even on failure).
			appendIndexEntry(cmd.ErrOrStderr(), root, evidenceDir)

			// Print blocked egress destinations if proxy mode was active. The
			// proxy is torn down first because that is what extracts the egress
			// telemetry into egress.events.jsonl; reading before teardown would
			// always report nothing blocked.
			if proxyEnv != nil {
				teardownProxy()
				printBlockedDestinations(cmd.ErrOrStderr(), evidenceDir)
			}

			var termErr *runner.TerminalStateError
			if errors.As(runErr, &termErr) {
				printNonSuccessOutput(cmd.OutOrStdout(), termErr.State, runOutput{
					RunID:        runID,
					EvidencePath: evidenceDir,
				}, termErr.Cause)
				return runErr
			}

			if runErr != nil {
				return runErr
			}

			cleanupWorktree = false

			printRunOutput(cmd.OutOrStdout(), runOutput{
				RunID:         runID,
				EvidencePath:  evidenceDir,
				WorkspacePath: wsPath,
				ContainerName: containerName,
			}, cfg.Attach)

			return nil
		},
	}

	cmd.Flags().Var((*run.DurationValue)(&cfg.Timeout), "timeout", "maximum run duration")
	cmd.Flags().Var((*run.DurationValue)(&cfg.Grace), "grace", "grace period after timeout before kill")
	cmd.Flags().StringVar(&cfg.Agent, "agent", cfg.Agent, "coding agent (claude-code|opencode)")
	cmd.Flags().StringVar(&cfg.Image, "image", cfg.Image, "container image override")
	cmd.Flags().StringVar(&cfg.Model, "model", cfg.Model, "model identifier for the agent")
	cmd.Flags().BoolVar(&cfg.Interactive, "interactive", cfg.Interactive, "require human approval for agent tool use")
	cmd.Flags().StringVar(&cfg.Egress, "egress", cfg.Egress, "egress mode (none|proxy|open|auto)")
	cmd.Flags().BoolVar(&cfg.UnsafeEgress, "unsafe-egress", cfg.UnsafeEgress, "alias for --egress open")
	cmd.Flags().StringArrayVar(&cfg.EgressAllow, "egress-allow", cfg.EgressAllow, "allowed egress destination (repeatable)")
	cmd.Flags().BoolVar(&cfg.EgressNoDefaults, "egress-no-defaults", cfg.EgressNoDefaults, "ignore default allowlists; only --egress-allow entries apply")
	cmd.Flags().StringArrayVar(&cfg.Pre, "pre", cfg.Pre, "pre-command to run before the agent (repeatable)")
	cmd.Flags().StringArrayVar(&cfg.Verify, "verify", cfg.Verify, "verify command to run after the agent (repeatable)")
	cmd.Flags().BoolVar(&cfg.Attach, "attach", cfg.Attach, "attach to the run session immediately")
	cmd.Flags().BoolVar(&cfg.MountAgentConfig, "mount-agent-config", cfg.MountAgentConfig, "mount the agent's default config directory read-only")
	cmd.Flags().BoolVar(&cfg.NoUpdateAgent, "no-update-agent", cfg.NoUpdateAgent, "skip agent auto-update")

	return cmd
}

// resolveAllowlistDeps holds injectable dependencies for allowlist resolution.
type resolveAllowlistDeps struct {
	xdgConfigHome string
	dirExists     func(string) bool
	readFile      func(string) ([]byte, error)
}

// resolveAllowlistCore loads user config and resolves the egress allowlist
// with full precedence: CLI > user_config > built_in. Dependencies are
// injected via deps for testability.
func resolveAllowlistCore(cfg run.Config, homeDir, resolvedEgress string, deps resolveAllowlistDeps) (*run.AllowlistResult, error) {
	// Load user config only when it can influence the resolved allowlist.
	// Skip when: egress is open/none (allowlist unused), CLI entries are
	// present (highest precedence), or --egress-no-defaults is set
	// (discards config and built-in).
	var userCfg *run.UserConfig
	if resolvedEgress == "proxy" && len(cfg.EgressAllow) == 0 && !cfg.EgressNoDefaults {
		configPath := run.UserConfigPath(deps.xdgConfigHome, homeDir, deps.dirExists)
		var err error
		userCfg, err = run.LoadUserConfig(configPath, deps.readFile)
		if err != nil {
			return nil, err
		}
	}

	// Build the built-in allowlist for the agent.
	// Skip provider resolution when a higher-precedence allowlist source
	// (CLI or user config) already determines egress destinations, because
	// ResolveAllowlist will return before consulting the built-in list.
	var agentEndpoints []adapter.Destination
	switch cfg.Agent {
	case "claude-code":
		agentEndpoints = adapter.ClaudeCodeEndpoints()
	case "opencode":
		if resolvedEgress == "proxy" && len(cfg.EgressAllow) == 0 && !cfg.EgressNoDefaults &&
			(userCfg == nil || len(userCfg.EgressAllow) == 0) {
			authPath := filepath.Join(homeDir, ".local", "share", "opencode", "auth.json")
			configDir := filepath.Join(homeDir, ".config", "opencode")
			provInfo, provErr := opencode.ResolveProviderFromPaths(authPath, configDir, deps.readFile)
			if provErr != nil {
				var unresolvable *opencode.ProviderUnresolvableError
				if !errors.As(provErr, &unresolvable) {
					if errors.Is(provErr, os.ErrNotExist) {
						return nil, &authmount.AuthMissingError{Agent: "opencode"}
					}
					return nil, provErr
				}
			}

			// Resolve model provider if --model has a prefix.
			modelProvider := opencode.ParseModelProvider(cfg.Model)
			var modelHost string
			if modelProvider != "" {
				var ok bool
				modelHost, ok = opencode.KnownProviderHost(modelProvider)
				if !ok {
					return nil, &opencode.ModelProviderUnknownError{Provider: modelProvider}
				}
			}

			// Determine the primary provider host.
			var configuredHost string
			var configuredIsOC bool
			if provErr == nil {
				configuredHost = provInfo.Host
				configuredIsOC = provInfo.IsOpenCodeHosted
			} else if modelHost != "" {
				configuredHost = modelHost
				configuredIsOC = opencode.IsOpenCodeHostedHost(modelHost)
			} else {
				return nil, provErr
			}

			includeOpenCodeAI := configuredIsOC || opencode.IsOpenCodeHostedHost(modelHost)
			agentEndpoints = adapter.OpenCodeEndpoints(configuredHost, includeOpenCodeAI)

			if modelHost != "" && modelHost != configuredHost {
				agentEndpoints = append(agentEndpoints, adapter.Destination{Host: modelHost, Port: 443})
			}
		}
	}

	fullBuiltIn := adapter.FullBuiltInAllowlist(agentEndpoints)
	builtInStrings := make([]string, len(fullBuiltIn))
	for i, d := range fullBuiltIn {
		builtInStrings[i] = d.String()
	}

	return run.ResolveAllowlist(cfg.EgressAllow, userCfg, builtInStrings, cfg.EgressNoDefaults, resolvedEgress)
}

// resolveRunAllowlist loads user config and resolves the egress allowlist
// with full precedence: CLI > user_config > built_in.
func resolveRunAllowlist(cfg run.Config, homeDir, resolvedEgress string) (*run.AllowlistResult, error) {
	return resolveAllowlistCore(cfg, homeDir, resolvedEgress, resolveAllowlistDeps{
		xdgConfigHome: os.Getenv("XDG_CONFIG_HOME"),
		dirExists: func(path string) bool {
			info, err := os.Stat(path)
			return err == nil && info.IsDir()
		},
		readFile: os.ReadFile,
	})
}

// appendRunningIndexEntry appends the initial running entry so attach can
// resolve live runs through the shared repository index.
func appendRunningIndexEntry(w io.Writer, repoRoot, evidenceDir string) {
	manifest, err := run.ReadManifest(evidenceDir)
	if err != nil {
		fmt.Fprintf(w, "warning: index entry skipped: %s\n", err)
		return
	}

	entry := run.IndexEntryFromManifest(manifest, string(runner.StateRunning))
	runsDir := filepath.Join(repoRoot, ".tessariq", "runs")
	if err := run.AppendIndex(runsDir, entry); err != nil {
		fmt.Fprintf(w, "warning: index entry skipped: %s\n", err)
	}
}

// appendIndexEntry reads the manifest and status from the evidence directory
// and appends an entry to index.jsonl. The index is supplementary to primary
// evidence artifacts, so failures emit a warning instead of failing the run.
func appendIndexEntry(w io.Writer, repoRoot, evidenceDir string) {
	manifest, err := run.ReadManifest(evidenceDir)
	if err != nil {
		fmt.Fprintf(w, "warning: index entry skipped: %s\n", err)
		return
	}

	status, err := runner.ReadStatus(evidenceDir)
	if err != nil {
		fmt.Fprintf(w, "warning: index entry skipped: %s\n", err)
		return
	}

	entry := run.IndexEntryFromManifest(manifest, string(status.State))
	runsDir := filepath.Join(repoRoot, ".tessariq", "runs")
	if err := run.AppendIndex(runsDir, entry); err != nil {
		fmt.Fprintf(w, "warning: index entry skipped: %s\n", err)
	}
}

// printInteractiveNote emits a stderr hint when the user explicitly requested
// --interactive without --attach, so they know how to reach the session.
func printInteractiveNote(w io.Writer, interactive, attach bool, sessionName string) {
	if interactive && !attach {
		fmt.Fprintf(w, "note: interactive mode without --attach; use 'tmux attach -t %s' to provide approval input\n", sessionName)
	}
}

func requiredImageBinaries(cfg run.Config, agentBinary string) []string {
	if cfg.Interactive {
		return []string{agentBinary}
	}
	return []string{"stdbuf", agentBinary}
}

// attachSessionFn is injectable for testing.
var attachSessionFn = func(ctx context.Context, name string) error {
	return tmux.AttachSession(ctx, name)
}

// runWithAttach runs the runner in a background goroutine, waits for the tmux
// session to be created, then attaches the terminal to it. The function blocks
// until the runner completes regardless of whether the attach succeeds.
func runWithAttach(ctx context.Context, r *runner.Runner, sessionName string, attachFn func(context.Context, string) error) error {
	sessionReady := make(chan struct{})
	r.SessionReady = sessionReady

	runDone := make(chan error, 1)
	go func() {
		runDone <- r.Run(ctx)
	}()
	return attachWhenSessionReady(ctx, sessionName, attachFn, sessionReady, runDone)
}

func attachWhenSessionReady(ctx context.Context, sessionName string, attachFn func(context.Context, string) error, sessionReady <-chan struct{}, runDone <-chan error) error {
	var runErr error
	runCompleted := false
	select {
	case <-sessionReady:
	case runErr = <-runDone:
		runCompleted = true
		// A fast run can finish after creating the session but before this
		// goroutine is scheduled. Prefer the ready session in that case.
		select {
		case <-sessionReady:
		default:
			return runErr
		}
	}

	attachErr := attachFn(ctx, sessionName)
	if !runCompleted {
		runErr = <-runDone
	}
	if runErr != nil {
		return runErr
	}
	if attachErr != nil {
		return fmt.Errorf("attach to run session: %w", attachErr)
	}
	return nil
}

// printBlockedDestinations reads egress events and prints guidance for blocked destinations.
func printBlockedDestinations(w io.Writer, evidenceDir string) {
	events, err := proxy.ReadEventsJSONL(evidenceDir)
	if err != nil || len(events) == 0 {
		return
	}

	fmt.Fprintf(w, "\nBlocked egress destinations:\n")
	seen := make(map[string]bool)
	for _, ev := range events {
		key := fmt.Sprintf("%s:%d", ev.Host, ev.Port)
		if seen[key] {
			continue
		}
		seen[key] = true
		fmt.Fprintf(w, "  - %s (blocked: %s)\n", key, ev.Reason)
	}
	fmt.Fprintf(w, "\nTo allow these destinations, use --egress-allow <host:port>.\n")
	fmt.Fprintf(w, "Or add them to ~/.config/tessariq/config.yaml under egress_allow.\n")
	fmt.Fprintf(w, "Or rerun with --unsafe-egress to bypass proxy enforcement.\n")
}

// optionalConfigWarning renders the stderr warning for a --mount-agent-config
// run whose optional config directory could not be mounted. It names configDir
// because that host path is the only thing the operator can act on; the agent
// name alone does not identify which directory was skipped. Statuses that need
// no warning (notably "mounted") return the empty string.
func optionalConfigWarning(status, agent, configDir string) string {
	var reason string
	switch status {
	case "missing_optional":
		reason = "not found"
	case "unreadable_optional":
		reason = "is not readable"
	default:
		return ""
	}
	return fmt.Sprintf("warning: optional config directory %s for %s %s; continuing with auth mounts only",
		configDir, agent, reason)
}
