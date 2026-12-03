package collie

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const pluginUsageText = `usage: collie plugin <command> [args]

Commands:
  ls | list [--refresh] [--json]               list installed plugins and status
  info <id> [--refresh] [--json]               show plugin details, permissions, and commands
  add <source> [--ref REF] [--id ID]... [--yes]
                                               preview and install plugin(s) from local path or Git URL
  start <id>                                   start a plugin service
  stop <id>                                    stop a plugin service
  restart <id>                                 restart a plugin service
  enable <id>                                  enable a plugin
  disable <id>                                 disable a plugin
  logs <id> [--lines N]                        show redacted plugin logs
  update <id> [--check] [--yes]                preview command/permission diff and update a plugin
  remove <id> [--purge]                        remove a plugin (alias: rm, uninstall; keeps config backup unless --purge)
  doctor [id] [--json]                         diagnose plugin manifest, prerequisites, permissions, and health
  validate [--strict] [--json] [dir]           validate a local plugin directory (default: current directory)
`

type pluginCLIRunner struct {
	callAPI   func(method, path string, body any, timeout time.Duration) ([]byte, error)
	in        io.Reader
	out       io.Writer
	errOut    io.Writer
	collieDir string
	home      string
	cwd       string
}

func defaultPluginCLIRunner() *pluginCLIRunner {
	home, _ := os.UserHomeDir()
	cwd, _ := os.Getwd()
	return &pluginCLIRunner{
		callAPI:   cliCallWithTimeout,
		in:        os.Stdin,
		out:       os.Stdout,
		errOut:    os.Stderr,
		collieDir: collieDir(),
		home:      home,
		cwd:       cwd,
	}
}

func cliPlugin(args []string) error {
	return defaultPluginCLIRunner().run(args)
}

func (r *pluginCLIRunner) run(args []string) error {
	if r.out == nil {
		r.out = os.Stdout
	}
	if r.errOut == nil {
		r.errOut = os.Stderr
	}
	if r.in == nil {
		r.in = strings.NewReader("")
	}
	if len(args) == 0 {
		return fmt.Errorf("usage: collie plugin ls|info|add|start|stop|restart|enable|disable|logs|update|remove|doctor|validate …")
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprint(r.out, pluginUsageText)
		return nil
	case "ls", "list":
		return r.cmdList(args[1:])
	case "info":
		return r.cmdInfo(args[1:])
	case "add", "install":
		return r.cmdAdd(args[1:])
	case "start", "stop", "restart", "enable", "disable", "check":
		return r.cmdAction(args[0], args[1:])
	case "logs":
		return r.cmdLogs(args[1:])
	case "update":
		return r.cmdUpdate(args[1:])
	case "remove", "rm", "uninstall":
		return r.cmdRemove(args[1:])
	case "doctor":
		return r.cmdDoctor(args[1:])
	case "validate":
		return r.cmdValidate(args[1:])
	default:
		return fmt.Errorf("unknown plugin command %q (supported: ls, info, add, start, stop, restart, enable, disable, logs, update, remove, doctor, validate)", args[0])
	}
}

func pluginCheckIcon(status string) string {
	switch status {
	case "ok":
		return "✓"
	case "warn":
		return "!"
	default:
		return "✗"
	}
}

func (r *pluginCLIRunner) promptYesNo(prompt string) (bool, error) {
	fmt.Fprint(r.out, prompt)
	rd := bufio.NewReader(r.in)
	line, err := rd.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes", nil
}

func (r *pluginCLIRunner) normalizeLocalSourceArg(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return s
	}
	if strings.HasPrefix(s, "-") || strings.Contains(s, "://") || strings.HasPrefix(strings.ToLower(s), "ext::") || localPluginGitAtRe.MatchString(s) {
		return s
	}
	if s == "~" || strings.HasPrefix(s, "~/") || filepath.IsAbs(s) {
		return s
	}
	base := r.cwd
	if base == "" {
		base, _ = os.Getwd()
	}
	if base != "" {
		return filepath.Clean(filepath.Join(base, s))
	}
	if abs, err := filepath.Abs(s); err == nil {
		return abs
	}
	return s
}

func (r *pluginCLIRunner) cmdList(args []string) error {
	fs := flag.NewFlagSet("plugin ls", flag.ContinueOnError)
	fs.SetOutput(r.errOut)
	refresh := fs.Bool("refresh", false, "force fresh status probes instead of cached results")
	asJSON := fs.Bool("json", false, "output raw JSON")
	reordered := reorderKnownFlagsFirst(args, map[string]bool{}, map[string]bool{"refresh": true, "json": true, "h": true, "help": true})
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("usage: collie plugin ls [--refresh] [--json]")
	}
	path := "/api/super/plugins"
	if *refresh {
		path += "?refresh=1"
	}
	b, err := r.callAPI("GET", path, nil, 30*time.Second)
	if err != nil {
		return err
	}
	if *asJSON {
		r.out.Write(b)
		if len(b) == 0 || b[len(b)-1] != '\n' {
			fmt.Fprintln(r.out)
		}
		return nil
	}
	var resp LocalPluginsListResponse
	if err := json.Unmarshal(b, &resp); err != nil {
		r.out.Write(b)
		return nil
	}
	if len(resp.Plugins) == 0 && len(resp.Errors) == 0 {
		fmt.Fprintln(r.out, "No plugins installed. Run `collie plugin add <path-or-git-url>` to install one.")
		return nil
	}
	if len(resp.Plugins) > 0 {
		fmt.Fprintf(r.out, "%-20s %-10s %-10s %-13s %s\n", "ID", "KIND", "VERSION", "STATE", "SUMMARY")
		for _, p := range resp.Plugins {
			state := orStr(p.State, "unknown")
			if p.ReadOnly {
				state += " (ro)"
			}
			sum := p.Summary
			if p.State == "error" && p.Error != "" {
				sum = p.Error
			}
			fmt.Fprintf(r.out, "%-20s %-10s %-10s %-13s %s\n", p.ID, p.Kind, p.Version, state, sum)
		}
	}
	fmt.Fprintf(r.out, "\nTotal: %d (running=%d, stopped=%d, error=%d)\n",
		resp.Summary.Total, resp.Summary.Running, resp.Summary.Stopped, resp.Summary.Error)
	if len(resp.Errors) > 0 {
		fmt.Fprintln(r.out, "\nLoad errors:")
		for _, e := range resp.Errors {
			fmt.Fprintf(r.out, "  ✗ %s (%s): %s\n", orStr(e.ID, "-"), e.Path, e.Error)
		}
	}
	return nil
}

func (r *pluginCLIRunner) cmdInfo(args []string) error {
	fs := flag.NewFlagSet("plugin info", flag.ContinueOnError)
	fs.SetOutput(r.errOut)
	refresh := fs.Bool("refresh", false, "force fresh status probe")
	asJSON := fs.Bool("json", false, "output raw JSON")
	reordered := reorderKnownFlagsFirst(args, map[string]bool{}, map[string]bool{"refresh": true, "json": true, "h": true, "help": true})
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: collie plugin info <id> [--refresh] [--json]")
	}
	targetID := strings.ToLower(strings.TrimSpace(fs.Arg(0)))
	path := "/api/super/plugins"
	if *refresh {
		path += "?refresh=1"
	}
	b, err := r.callAPI("GET", path, nil, 30*time.Second)
	if err != nil {
		return err
	}
	var resp LocalPluginsListResponse
	if err := json.Unmarshal(b, &resp); err != nil {
		return err
	}
	var found *LocalPluginView
	for i := range resp.Plugins {
		if strings.EqualFold(resp.Plugins[i].ID, targetID) {
			found = &resp.Plugins[i]
			break
		}
	}
	if found == nil {
		return fmt.Errorf("unknown plugin %q", targetID)
	}
	if *asJSON {
		out, _ := json.MarshalIndent(found, "", "  ")
		fmt.Fprintln(r.out, string(out))
		return nil
	}

	sv := found.SchemaVersion
	if sv == 0 {
		sv = 1
	}
	fmt.Fprintf(r.out, "ID:           %s\n", found.ID)
	fmt.Fprintf(r.out, "Name:         %s\n", found.Name)
	if found.Subtitle != "" {
		fmt.Fprintf(r.out, "Subtitle:     %s\n", found.Subtitle)
	}
	fmt.Fprintf(r.out, "Description:  %s\n", found.Description)
	fmt.Fprintf(r.out, "Kind:         %s\n", found.Kind)
	fmt.Fprintf(r.out, "Version:      %s (schema v%d)\n", found.Version, sv)
	if found.MinCollieVersion != "" {
		fmt.Fprintf(r.out, "Min Collie:   %s\n", found.MinCollieVersion)
	}
	fmt.Fprintf(r.out, "State:        %s (enabled=%v)\n", found.State, found.Enabled)
	if found.Summary != "" {
		fmt.Fprintf(r.out, "Summary:      %s\n", found.Summary)
	}
	if found.Error != "" {
		fmt.Fprintf(r.out, "Error:        %s\n", found.Error)
	}
	if found.PID > 0 {
		pidLine := strconv.Itoa(found.PID)
		if found.UptimeSec > 0 {
			pidLine += " (uptime " + formatDurationBrief(found.UptimeSec) + ")"
		}
		fmt.Fprintf(r.out, "PID:          %s\n", pidLine)
	}
	if found.Author != "" {
		fmt.Fprintf(r.out, "Author:       %s\n", found.Author)
	}
	if found.License != "" {
		fmt.Fprintf(r.out, "License:      %s\n", found.License)
	}
	if found.Repository != "" {
		fmt.Fprintf(r.out, "Repository:   %s\n", found.Repository)
	}
	if found.WebURL != "" {
		fmt.Fprintf(r.out, "Web URL:      %s\n", found.WebURL)
	}
	if len(found.Keywords) > 0 {
		fmt.Fprintf(r.out, "Keywords:     %s\n", strings.Join(found.Keywords, ", "))
	}
	fmt.Fprintf(r.out, "Install dir:  %s\n", found.InstallDir)
	if found.Source != "" {
		fmt.Fprintf(r.out, "Source:       %s\n", found.Source)
	}
	if found.Manager != "" {
		fmt.Fprintf(r.out, "Manager:      %s\n", found.Manager)
	}
	if found.ConfigPath != "" {
		fmt.Fprintf(r.out, "Config path:  %s\n", found.ConfigPath)
	}
	if found.LogSource != "" {
		fmt.Fprintf(r.out, "Log source:   %s\n", found.LogSource)
	}
	if found.ReadOnly {
		fmt.Fprintf(r.out, "Read-only:    true (%s)\n", found.LegacySource)
	}
	if found.DuplicateWarning != "" {
		fmt.Fprintf(r.out, "Warning:      %s\n", found.DuplicateWarning)
	}
	if found.Requires != nil {
		fmt.Fprintln(r.out, "Requires:")
		if len(found.Requires.OS) > 0 {
			fmt.Fprintf(r.out, "  os:           %s\n", strings.Join(found.Requires.OS, ", "))
		}
		if len(found.Requires.Bins) > 0 {
			fmt.Fprintf(r.out, "  bins:         %s\n", strings.Join(found.Requires.Bins, ", "))
		}
		if len(found.Requires.MinVersions) > 0 {
			keys := make([]string, 0, len(found.Requires.MinVersions))
			for k := range found.Requires.MinVersions {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			parts := make([]string, 0, len(keys))
			for _, k := range keys {
				parts = append(parts, k+">="+found.Requires.MinVersions[k])
			}
			fmt.Fprintf(r.out, "  min_versions: %s\n", strings.Join(parts, ", "))
		}
	}
	r.writePermissionsSection(found.Permissions)
	r.writeCommandsSection(found.Commands)
	if len(found.ConfigSchema) > 0 {
		fmt.Fprintf(r.out, "Config fields (%d):\n", len(found.ConfigSchema))
		for _, f := range found.ConfigSchema {
			reqMark := ""
			if f.Required {
				reqMark = " [required]"
			}
			fmt.Fprintf(r.out, "  - %s (%s)%s\n", f.Key, f.Type, reqMark)
		}
	}
	return nil
}

func (r *pluginCLIRunner) writePermissionsSection(perm *LocalPluginPermissions) {
	fmt.Fprintln(r.out, "Permissions:")
	if perm == nil || (perm.Access == "" && len(perm.HubScopes) == 0 && len(perm.Network) == 0 && perm.WriteConfirmation == "") {
		fmt.Fprintln(r.out, "  (not declared / v1 manifest)")
		return
	}
	if perm.Access != "" {
		fmt.Fprintf(r.out, "  access:             %s\n", perm.Access)
	}
	if len(perm.HubScopes) > 0 {
		fmt.Fprintf(r.out, "  hub_scopes:         %s\n", strings.Join(perm.HubScopes, ", "))
	}
	if len(perm.Network) > 0 {
		fmt.Fprintf(r.out, "  network:            %s\n", strings.Join(perm.Network, ", "))
	}
	if perm.WriteConfirmation != "" {
		fmt.Fprintf(r.out, "  write_confirmation: %s\n", perm.WriteConfirmation)
	}
}

func (r *pluginCLIRunner) writeCommandsSection(cmds map[string][]string) {
	fmt.Fprintln(r.out, "Commands:")
	if len(cmds) == 0 {
		fmt.Fprintln(r.out, "  (none)")
		return
	}
	keys := make([]string, 0, len(cmds))
	for k := range cmds {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(r.out, "  %-14s %s\n", k+":", strings.Join(cmds[k], " "))
	}
}

func (r *pluginCLIRunner) writeCompatSection(compat *LocalPluginCompatCheck) {
	fmt.Fprintln(r.out, "Compatibility & Prerequisites:")
	if compat == nil || len(compat.Checks) == 0 {
		fmt.Fprintln(r.out, "  ✓ no version or prerequisite constraints declared")
		return
	}
	for _, c := range compat.Checks {
		fmt.Fprintf(r.out, "  %s %-22s %s\n", pluginCheckIcon(c.Status), c.Name, c.Message)
	}
	if !compat.Compatible {
		fmt.Fprintln(r.out, "  ! WARNING: One or more compatibility or prerequisite checks failed.")
	}
}

func (r *pluginCLIRunner) writeDiffSection(diff *LocalPluginUpdateDiff) {
	if diff == nil || !diff.HasChanges || len(diff.Changes) == 0 {
		return
	}
	fmt.Fprintln(r.out, "Security Diff (old vs candidate plugin.json):")
	for _, ch := range diff.Changes {
		tag := "[INFO]"
		switch ch.Severity {
		case "high":
			tag = "[HIGH]"
		case "medium":
			tag = "[MED]"
		}
		fmt.Fprintf(r.out, "  %s %-28s %s\n", tag, ch.Field, ch.Summary)
	}
	if diff.RequiresConfirmation {
		fmt.Fprintln(r.out, "  ! WARNING: Candidate adds/modifies executable commands or escalates permissions.")
	}
}

func (r *pluginCLIRunner) cmdAdd(args []string) error {
	fs := flag.NewFlagSet("plugin add", flag.ContinueOnError)
	fs.SetOutput(r.errOut)
	ref := fs.String("ref", "", "optional Git branch, tag, or ref")
	yes := fs.Bool("yes", false, "skip interactive y/N confirmation (for scripts)")
	var ids flagList
	fs.Var(&ids, "id", "specific plugin id(s) to install from a multi-plugin pack (repeatable)")
	reordered := reorderKnownFlagsFirst(args,
		map[string]bool{"ref": true, "id": true},
		map[string]bool{"yes": true, "h": true, "help": true},
	)
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: collie plugin add <source> [--ref REF] [--id ID]... [--yes]")
	}
	source := r.normalizeLocalSourceArg(fs.Arg(0))
	timeout := localPluginInstallTimeout + 15*time.Second

	// Step 1: Read-only preview
	pvBytes, err := r.callAPI("POST", "/api/super/plugins/install/preview", map[string]any{
		"source": source,
		"ref":    strings.TrimSpace(*ref),
	}, timeout)
	if err != nil {
		return err
	}
	var pv LocalPluginPreviewResponse
	if err := json.Unmarshal(pvBytes, &pv); err != nil {
		return fmt.Errorf("parse preview response: %w", err)
	}
	if len(pv.Plugins) == 0 {
		return fmt.Errorf("source contains no installable plugins")
	}

	// Filter selected IDs if --id was specified
	selectedSet := map[string]bool{}
	var selectedIDs []string
	if len(ids) > 0 {
		byID := map[string]bool{}
		for _, p := range pv.Plugins {
			byID[p.ID] = true
		}
		for _, rawID := range ids {
			id := strings.ToLower(strings.TrimSpace(rawID))
			if !byID[id] {
				return fmt.Errorf("plugin %q not found in source preview", rawID)
			}
			if !selectedSet[id] {
				selectedSet[id] = true
				selectedIDs = append(selectedIDs, id)
			}
		}
	} else {
		for _, p := range pv.Plugins {
			selectedSet[p.ID] = true
			selectedIDs = append(selectedIDs, p.ID)
		}
	}

	// Render preview summary
	sourceInfo := fmt.Sprintf("%s (%s", source, pv.SourceType)
	if pv.ResolvedRef != "" {
		sourceInfo += ", ref=" + pv.ResolvedRef
	}
	if pv.Commit != "" {
		sourceInfo += ", commit=" + pv.Commit
	}
	sourceInfo += ")"
	fmt.Fprintf(r.out, "Source: %s\n", sourceInfo)

	hasRiskyDiff := false
	for _, p := range pv.Plugins {
		if !selectedSet[p.ID] {
			continue
		}
		sv := p.SchemaVersion
		if sv == 0 {
			sv = 1
		}
		fmt.Fprintf(r.out, "\nPlugin: %s (%s) · kind=%s · version=%s · schema=v%d\n", p.ID, p.Name, p.Kind, p.Version, sv)
		if p.AlreadyInstalled {
			fmt.Fprintf(r.out, "Upgrade: %s -> %s (target: %s)\n", orStr(p.ExistingVersion, "unknown"), p.Version, p.TargetDir)
		} else {
			fmt.Fprintf(r.out, "Target:  %s\n", p.TargetDir)
		}
		if p.WebURL != "" {
			fmt.Fprintf(r.out, "Web URL: %s\n", p.WebURL)
		}
		if p.ManifestSHA256 != "" {
			sha := p.ManifestSHA256
			if len(sha) > 16 {
				sha = sha[:16] + "…"
			}
			fmt.Fprintf(r.out, "SHA-256: %s\n", sha)
		}
		r.writeCompatSection(p.Compat)
		r.writePermissionsSection(p.Permissions)
		r.writeCommandsSection(p.Commands)
		if p.Diff != nil && p.Diff.HasChanges {
			r.writeDiffSection(p.Diff)
			if p.Diff.RequiresConfirmation {
				hasRiskyDiff = true
			}
		}
	}

	if !*yes {
		prompt := "\nProceed with install? [y/N]: "
		if hasRiskyDiff {
			prompt = "\nAccept command/permission changes above and proceed with install? [y/N]: "
		}
		ok, perr := r.promptYesNo(prompt)
		if perr != nil {
			return perr
		}
		if !ok {
			fmt.Fprintln(r.out, "Install canceled.")
			return nil
		}
	}

	// Step 2: Confirm install
	instBytes, err := r.callAPI("POST", "/api/super/plugins/install", LocalPluginInstallRequest{
		PreviewToken: pv.PreviewToken,
		SelectedIDs:  selectedIDs,
	}, timeout)
	if err != nil {
		return err
	}
	var res struct {
		OK      bool              `json:"ok"`
		Plugins []LocalPluginView `json:"plugins"`
		Output  string            `json:"output"`
	}
	if err := json.Unmarshal(instBytes, &res); err != nil {
		r.out.Write(instBytes)
		return nil
	}
	for _, p := range res.Plugins {
		fmt.Fprintf(r.out, "✓ Installed %s v%s (%s)\n", p.ID, p.Version, p.State)
	}
	if strings.TrimSpace(res.Output) != "" {
		fmt.Fprintln(r.out, res.Output)
	}
	return nil
}

func (r *pluginCLIRunner) cmdAction(action string, args []string) error {
	fs := flag.NewFlagSet("plugin "+action, flag.ContinueOnError)
	fs.SetOutput(r.errOut)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: collie plugin %s <id>", action)
	}
	id := strings.ToLower(strings.TrimSpace(fs.Arg(0)))
	b, err := r.callAPI("POST", "/api/super/plugins/"+url.PathEscape(id)+"/action", map[string]any{
		"action": action,
	}, 35*time.Second)
	if err != nil {
		return err
	}
	var res struct {
		OK     bool            `json:"ok"`
		Plugin LocalPluginView `json:"plugin"`
		Output string          `json:"output"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		r.out.Write(b)
		return nil
	}
	fmt.Fprintf(r.out, "✓ %s %s: state=%s (%s)\n", action, res.Plugin.ID, res.Plugin.State, orStr(res.Plugin.Summary, "ok"))
	if strings.TrimSpace(res.Output) != "" {
		fmt.Fprintln(r.out, res.Output)
	}
	return nil
}

func (r *pluginCLIRunner) cmdLogs(args []string) error {
	fs := flag.NewFlagSet("plugin logs", flag.ContinueOnError)
	fs.SetOutput(r.errOut)
	lines := fs.Int("lines", 0, "number of tail lines to show")
	reordered := reorderKnownFlagsFirst(args, map[string]bool{"lines": true}, map[string]bool{"h": true, "help": true})
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: collie plugin logs <id> [--lines N]")
	}
	id := strings.ToLower(strings.TrimSpace(fs.Arg(0)))
	path := "/api/super/plugins/" + url.PathEscape(id) + "/logs"
	if *lines > 0 {
		path += "?lines=" + strconv.Itoa(*lines)
	}
	b, err := r.callAPI("GET", path, nil, 20*time.Second)
	if err != nil {
		return err
	}
	var resp LocalPluginLogsResponse
	if err := json.Unmarshal(b, &resp); err != nil {
		r.out.Write(b)
		return nil
	}
	if len(resp.Lines) == 0 {
		fmt.Fprintf(r.out, "(no log output from %s)\n", resp.Source)
		return nil
	}
	for _, ln := range resp.Lines {
		fmt.Fprintln(r.out, ln)
	}
	return nil
}

func (r *pluginCLIRunner) cmdUpdate(args []string) error {
	fs := flag.NewFlagSet("plugin update", flag.ContinueOnError)
	fs.SetOutput(r.errOut)
	yes := fs.Bool("yes", false, "skip interactive y/N confirmation (for scripts)")
	checkOnly := fs.Bool("check", false, "preview available update and security diff without applying")
	reordered := reorderKnownFlagsFirst(args, map[string]bool{}, map[string]bool{"yes": true, "check": true, "h": true, "help": true})
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: collie plugin update <id> [--check] [--yes]")
	}
	id := strings.ToLower(strings.TrimSpace(fs.Arg(0)))
	timeout := localPluginInstallTimeout + 15*time.Second

	// Step 1: Dry-run update preview & manifest diff
	dryBytes, err := r.callAPI("POST", "/api/super/plugins/"+url.PathEscape(id)+"/update", LocalPluginUpdateRequest{
		DryRun: true,
	}, timeout)
	if err != nil {
		return err
	}
	var dryResp LocalPluginUpdateResponse
	if err := json.Unmarshal(dryBytes, &dryResp); err != nil {
		return fmt.Errorf("parse update preview: %w", err)
	}

	diff := dryResp.Diff
	if diff == nil && dryResp.Manifest != nil {
		diff = dryResp.Manifest.Diff
	}
	hasDiff := diff != nil && diff.HasChanges

	fmt.Fprintf(r.out, "Plugin:  %s\n", id)
	verLine := fmt.Sprintf("%s -> %s", orStr(dryResp.CurrentVersion, "unknown"), orStr(dryResp.LatestVersion, "unknown"))
	if dryResp.CurrentCommit != "" || dryResp.LatestCommit != "" {
		verLine += fmt.Sprintf(" (commit %s -> %s)", orStr(dryResp.CurrentCommit, "-"), orStr(dryResp.LatestCommit, "-"))
	}
	fmt.Fprintf(r.out, "Version: %s\n", verLine)

	if dryResp.Manifest != nil {
		if dryResp.Manifest.ManifestSHA256 != "" {
			sha := dryResp.Manifest.ManifestSHA256
			if len(sha) > 16 {
				sha = sha[:16] + "…"
			}
			fmt.Fprintf(r.out, "SHA-256: %s\n", sha)
		}
		r.writeCompatSection(dryResp.Manifest.Compat)
		r.writePermissionsSection(dryResp.Manifest.Permissions)
		r.writeCommandsSection(dryResp.Manifest.Commands)
	}
	if hasDiff {
		r.writeDiffSection(diff)
	}

	if !dryResp.HasUpdate && !hasDiff {
		fmt.Fprintf(r.out, "Plugin %s is already up to date (%s).\n", id, dryResp.CurrentVersion)
		return nil
	}
	if *checkOnly {
		return nil
	}

	if !*yes {
		prompt := "\nProceed with update? [y/N]: "
		if diff != nil && diff.RequiresConfirmation {
			prompt = "\nAccept the command/permission changes above and apply update? [y/N]: "
		}
		ok, perr := r.promptYesNo(prompt)
		if perr != nil {
			return perr
		}
		if !ok {
			fmt.Fprintln(r.out, "Update canceled.")
			return nil
		}
	}

	// Step 2: Apply confirmed update
	applyBytes, err := r.callAPI("POST", "/api/super/plugins/"+url.PathEscape(id)+"/update", LocalPluginUpdateRequest{
		PreviewToken: dryResp.PreviewToken,
	}, timeout)
	if err != nil {
		return err
	}
	var applyResp LocalPluginUpdateResponse
	if err := json.Unmarshal(applyBytes, &applyResp); err != nil {
		r.out.Write(applyBytes)
		return nil
	}
	state := "ok"
	newVer := applyResp.LatestVersion
	if applyResp.Plugin != nil {
		state = applyResp.Plugin.State
		newVer = applyResp.Plugin.Version
	}
	fmt.Fprintf(r.out, "✓ Updated %s -> v%s (%s)\n", id, newVer, state)
	if strings.TrimSpace(applyResp.Output) != "" {
		fmt.Fprintln(r.out, applyResp.Output)
	}
	return nil
}

func (r *pluginCLIRunner) cmdRemove(args []string) error {
	fs := flag.NewFlagSet("plugin remove", flag.ContinueOnError)
	fs.SetOutput(r.errOut)
	purge := fs.Bool("purge", false, "also delete saved config.json and plugin secrets")
	reordered := reorderKnownFlagsFirst(args, map[string]bool{}, map[string]bool{"purge": true, "h": true, "help": true})
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: collie plugin remove <id> [--purge]")
	}
	id := strings.ToLower(strings.TrimSpace(fs.Arg(0)))
	keep := "1"
	if *purge {
		keep = "0"
	}
	_, err := r.callAPI("DELETE", "/api/super/plugins/"+url.PathEscape(id)+"?keep_config="+keep, nil, localPluginInstallTimeout+10*time.Second)
	if err != nil {
		return err
	}
	if *purge {
		fmt.Fprintf(r.out, "✓ Removed plugin %s (config and secrets purged)\n", id)
	} else {
		fmt.Fprintf(r.out, "✓ Removed plugin %s (config backup preserved)\n", id)
	}
	return nil
}

func (r *pluginCLIRunner) cmdDoctor(args []string) error {
	fs := flag.NewFlagSet("plugin doctor", flag.ContinueOnError)
	fs.SetOutput(r.errOut)
	asJSON := fs.Bool("json", false, "output raw JSON")
	reordered := reorderKnownFlagsFirst(args, map[string]bool{}, map[string]bool{"json": true, "h": true, "help": true})
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("usage: collie plugin doctor [id] [--json]")
	}
	path := "/api/super/plugins/doctor"
	if fs.NArg() == 1 {
		id := strings.ToLower(strings.TrimSpace(fs.Arg(0)))
		path += "?id=" + url.QueryEscape(id)
	}
	b, err := r.callAPI("GET", path, nil, 35*time.Second)
	if err != nil {
		return err
	}
	var resp LocalPluginDoctorResponse
	if err := json.Unmarshal(b, &resp); err != nil {
		r.out.Write(b)
		return nil
	}
	if *asJSON {
		out, _ := json.MarshalIndent(resp, "", "  ")
		fmt.Fprintln(r.out, string(out))
		if !resp.Healthy {
			return fmt.Errorf("plugin doctor found unhealthy checks")
		}
		return nil
	}

	fmt.Fprintf(r.out, "Collie: %s · OS: %s\n", orStr(resp.CollieVersion, "dev"), resp.OS)
	if len(resp.Reports) == 0 && len(resp.Errors) == 0 {
		fmt.Fprintln(r.out, "No plugins installed.")
		return nil
	}
	for _, rep := range resp.Reports {
		statusTag := "healthy"
		if !rep.Healthy {
			statusTag = "issues found"
		}
		fmt.Fprintf(r.out, "\n%s (%s v%s) — %s\n", rep.ID, rep.Kind, rep.Version, statusTag)
		for _, c := range rep.Checks {
			fmt.Fprintf(r.out, "  %s %-24s %s\n", pluginCheckIcon(c.Status), c.Name, c.Message)
		}
	}
	if len(resp.Errors) > 0 {
		fmt.Fprintln(r.out, "\nLoad errors:")
		for _, e := range resp.Errors {
			fmt.Fprintf(r.out, "  ✗ %s (%s): %s\n", orStr(e.ID, "-"), e.Path, e.Error)
		}
	}
	if !resp.Healthy {
		return fmt.Errorf("plugin doctor found unhealthy checks")
	}
	return nil
}

func (r *pluginCLIRunner) cmdValidate(args []string) error {
	fs := flag.NewFlagSet("plugin validate", flag.ContinueOnError)
	fs.SetOutput(r.errOut)
	strict := fs.Bool("strict", false, "fail on unknown manifest fields, missing v2 permissions, or host OS mismatch")
	asJSON := fs.Bool("json", false, "output raw JSON")
	reordered := reorderKnownFlagsFirst(args, map[string]bool{}, map[string]bool{"strict": true, "json": true, "h": true, "help": true})
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("usage: collie plugin validate [--strict] [--json] [dir]")
	}
	dir := r.cwd
	if dir == "" {
		dir = "."
	}
	if fs.NArg() == 1 {
		arg := strings.TrimSpace(fs.Arg(0))
		if arg != "" {
			if arg == "~" || strings.HasPrefix(arg, "~/") || filepath.IsAbs(arg) {
				dir = arg
			} else if r.cwd != "" {
				dir = filepath.Clean(filepath.Join(r.cwd, arg))
			} else {
				dir = arg
			}
		}
	}

	results, err := ValidatePluginDir(dir, r.collieDir, r.home, *strict)
	if err != nil {
		return err
	}
	allValid := true
	for _, res := range results {
		if !res.Valid {
			allValid = false
		}
	}
	if *asJSON {
		out, _ := json.MarshalIndent(results, "", "  ")
		fmt.Fprintln(r.out, string(out))
		if !allValid {
			return fmt.Errorf("plugin validation failed")
		}
		return nil
	}

	for i, res := range results {
		if i > 0 {
			fmt.Fprintln(r.out)
		}
		header := res.ManifestPath
		if res.ID != "" {
			header = fmt.Sprintf("%s (%s v%s, schema v%d) — %s", res.ID, res.Kind, res.Version, res.SchemaVersion, res.ManifestPath)
		}
		if res.Valid {
			fmt.Fprintf(r.out, "✓ %s\n", header)
		} else {
			fmt.Fprintf(r.out, "✗ %s\n", header)
		}
		for _, c := range res.Checks {
			fmt.Fprintf(r.out, "  %s %-24s %s\n", pluginCheckIcon(c.Status), c.Name, c.Message)
		}
	}
	if !allValid {
		return fmt.Errorf("plugin validation failed")
	}
	return nil
}
