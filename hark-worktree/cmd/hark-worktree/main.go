package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
)

type exitError int

func (e exitError) Error() string { return "exit " + strconv.Itoa(int(e)) }

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		var ee exitError
		if errors.As(err, &ee) {
			os.Exit(int(ee))
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, topHelp)
		return exitError(2)
	}
	cmd, rest := args[0], args[1:]
	if cmd == "--help" || cmd == "-h" || cmd == "help" {
		fmt.Fprint(stdout, topHelp)
		return nil
	}
	help, ok := cmdHelp[cmd]
	if !ok {
		return fmt.Errorf("unknown command %q; see hark worktree --help", cmd)
	}
	for _, a := range rest {
		if a == "--help" || a == "-h" {
			fmt.Fprint(stdout, help)
			return nil
		}
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var dir, from, session string
	var asJSON bool
	switch cmd {
	case "new":
		fs.StringVar(&dir, "dir", "", "")
		fs.StringVar(&from, "from", "", "")
	case "list":
		fs.BoolVar(&asJSON, "json", false, "")
	case "claim":
		fs.StringVar(&session, "session", "", "")
	}
	if err := fs.Parse(reorder(rest, fs)); err != nil {
		return fmt.Errorf("%v; see hark worktree %s --help", err, cmd)
	}
	pos := fs.Args()
	maxPos := 1
	if cmd == "list" {
		maxPos = 0
	}
	if len(pos) > maxPos || ((cmd == "new" || cmd == "archive") && len(pos) != 1) {
		return fmt.Errorf("wrong arguments; see hark worktree %s --help", cmd)
	}
	arg := ""
	if len(pos) == 1 {
		arg = pos[0]
	}
	switch cmd {
	case "new":
		return cmdNew(arg, dir, from, stdout, stderr)
	case "list":
		return cmdList(asJSON, stdout)
	case "archive":
		return cmdArchive(arg, stdout)
	case "check":
		if err := check(arg); err != nil {
			fmt.Fprintln(stderr, "error: "+err.Error())
			return exitError(1)
		}
		return nil
	default:
		return cmdClaim(session, arg, stdout)
	}
}

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var eb strings.Builder
	cmd.Stderr = &eb
	out, err := cmd.Output()
	if err != nil && eb.Len() == 0 {
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	if err != nil {
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(eb.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

func repoRoot(dir string) (string, error) {
	// Twice, as from a submodule the first is a directory in the .git of the repository around it.
	for range 2 {
		common, err := git(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil {
			return "", err
		}
		dir = filepath.Dir(common)
	}
	return dir, nil
}

func owner(root, branch string) string {
	out, _ := git(root, "config", "--get", "branch."+branch+".harkSession")
	return out
}

func setOwner(root, branch, id string) error {
	_, err := git(root, "config", "branch."+branch+".harkSession", id)
	return err
}

func baseBranch(root string) (string, error) {
	if b, err := git(root, "config", "--get", "hark.baseBranch"); err == nil && b != "" {
		return b, nil
	}
	if ref, err := git(root, "symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD"); err == nil && ref != "" {
		return strings.TrimPrefix(ref, "origin/"), nil
	}
	if b, err := git(root, "symbolic-ref", "-q", "--short", "HEAD"); err == nil && b != "" {
		return b, nil
	}
	return "", errors.New("cannot tell the default branch: set it with `git config hark.baseBranch BRANCH`")
}

func worktreesDir(root, flagDir string) string {
	d := flagDir
	if d == "" {
		d, _ = git(root, "config", "--get", "hark.worktreesDir")
	}
	if d == "" {
		return filepath.Join(filepath.Dir(root), "worktrees")
	}
	if !filepath.IsAbs(d) {
		d = filepath.Join(root, d)
	}
	return filepath.Clean(d)
}

func cmdNew(name, dir, from string, stdout, stderr io.Writer) error {
	root, err := repoRoot(".")
	if err != nil {
		return err
	}
	if _, err := git(root, "check-ref-format", "--branch", name); err != nil || name == "" || strings.ContainsAny(name, "/@") {
		return fmt.Errorf("invalid branch name %q", name)
	}
	base := from
	if base == "" {
		if base, err = baseBranch(root); err != nil {
			return err
		}
	}
	if _, err := git(root, "rev-parse", "--verify", "-q", base+"^{commit}"); err != nil {
		return fmt.Errorf("no base branch %q", base)
	}
	path := filepath.Join(worktreesDir(root, dir), name)
	if _, err := git(root, "rev-parse", "--verify", "-q", "refs/heads/"+name); err == nil {
		return fmt.Errorf("branch %s already exists", name)
	}
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%s already exists", path)
	}
	id := os.Getenv("HARK_SESSION_ID")
	if id != "" {
		if err := recordAdded(id, place{root, path, name}); err != nil {
			return err
		}
	}
	if _, err := git(root, "worktree", "add", path, "-b", name, base); err != nil {
		return err
	}
	if id != "" {
		if err := setOwner(root, name, id); err != nil {
			return err
		}
	} else {
		fmt.Fprintln(stderr, "error: not in a hark session: no owner recorded")
	}
	fmt.Fprintln(stdout, path)
	return nil
}

type worktree struct {
	Path   string `json:"path"`
	Branch string `json:"branch"`
	Owner  string `json:"owner"`
	Ahead  int    `json:"ahead"`
}

// checkout is a worktree as git lists it, the main checkout first. A detached one has no branch.
type checkout struct {
	path, branch string
	bare, locked bool
	lockReason   string
}

func checkouts(root string) ([]checkout, error) {
	out, err := git(root, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var all []checkout
	for _, block := range strings.Split(out, "\n\n") {
		var c checkout
		for _, line := range strings.Split(block, "\n") {
			switch k, v, _ := strings.Cut(line, " "); k {
			case "worktree":
				c.path = v
			case "branch":
				c.branch = strings.TrimPrefix(v, "refs/heads/")
			case "bare":
				c.bare = true
			case "locked":
				c.locked, c.lockReason = true, v
			}
		}
		all = append(all, c)
	}
	return all, nil
}

func cmdList(asJSON bool, stdout io.Writer) error {
	root, err := repoRoot(".")
	if err != nil {
		return err
	}
	all, err := checkouts(root)
	if err != nil {
		return err
	}
	base, baseErr := baseBranch(root)
	rows := []worktree{}
	for _, c := range all {
		if c.bare {
			continue
		}
		w := worktree{Path: c.path, Branch: "(detached)", Owner: "-"}
		if c.branch != "" {
			w.Branch = c.branch
			if o := owner(root, w.Branch); o != "" {
				w.Owner = o
			}
			if n, err := git(root, "rev-list", "--count", base+".."+w.Branch); baseErr == nil && err == nil {
				w.Ahead, _ = strconv.Atoi(n)
			}
		}
		rows = append(rows, w)
	}
	if asJSON {
		enc := json.NewEncoder(stdout)
		return enc.Encode(rows)
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "PATH\tBRANCH\tOWNER\tAHEAD")
	for _, w := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\n", w.Path, w.Branch, w.Owner, w.Ahead)
	}
	return tw.Flush()
}

func currentBranch(dir string) (string, error) {
	b, err := git(dir, "symbolic-ref", "--short", "-q", "HEAD")
	if err == nil && b != "" {
		return b, nil
	}
	gitDir, err := git(dir, "rev-parse", "--path-format=absolute", "--git-dir")
	if err != nil {
		return "", err
	}
	for _, f := range []string{"rebase-merge/head-name", "rebase-apply/head-name"} {
		data, err := os.ReadFile(filepath.Join(gitDir, f))
		if err == nil {
			if n := strings.TrimPrefix(strings.TrimSpace(string(data)), "refs/heads/"); n != "" && n != "detached HEAD" {
				return n, nil
			}
		}
	}
	return "", errors.New("detached HEAD outside a rebase: no branch to edit")
}

func check(branch string) error {
	sid := os.Getenv("HARK_SESSION_ID")
	if sid == "" {
		return nil
	}
	if branch == "" {
		b, err := currentBranch(".")
		if err != nil {
			return err
		}
		branch = b
	}
	root, err := repoRoot(".")
	if err != nil {
		return err
	}
	base, err := baseBranch(root)
	if err != nil {
		return err
	}
	if branch == base {
		return fmt.Errorf("%s is the default branch: it is landed only by fast-forward from the main checkout, never edited in a worktree", branch)
	}
	o := owner(root, branch)
	if o == "" {
		return fmt.Errorf("branch %s has no recorded owner; run `hark worktree claim` to own it", branch)
	}
	if o == sid {
		return nil
	}
	return fmt.Errorf("branch %s is owned by session %s, not by %s", branch, o, sid)
}

func cmdClaim(session, branch string, stdout io.Writer) error {
	sid := os.Getenv("HARK_SESSION_ID")
	force := false
	if sid == "" {
		if session == "" {
			return errors.New("outside a session, claim needs --session ID")
		}
		sid, force = session, true
	}
	current := branch == ""
	if branch == "" {
		b, err := currentBranch(".")
		if err != nil {
			return err
		}
		branch = b
	}
	root, err := repoRoot(".")
	if err != nil {
		return err
	}
	if base, err := baseBranch(root); err == nil && branch == base {
		return fmt.Errorf("%s is the default branch and cannot be claimed", branch)
	}
	if _, err := git(root, "rev-parse", "--verify", "-q", "refs/heads/"+branch); err != nil {
		return fmt.Errorf("no branch %s", branch)
	}
	o := owner(root, branch)
	if o != "" && o != sid && !force {
		return fmt.Errorf("branch %s is owned by session %s; only the user can reassign it, with hark worktree claim --session ID outside a session", branch, o)
	}
	all, err := checkouts(root)
	if err != nil {
		return err
	}
	path := none
	if i := slices.IndexFunc(all, func(c checkout) bool { return c.branch == branch }); i >= 0 {
		path = all[i].path
	} else if current {
		if path, err = git(".", "rev-parse", "--show-toplevel"); err != nil {
			return err
		}
	}
	if err := recordAdded(sid, place{root, path, branch}); err != nil {
		return err
	}
	if err := setOwner(root, branch, sid); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s owned by %s\n", branch, sid)
	return nil
}

func reorder(args []string, fs *flag.FlagSet) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			pos = append(pos, a)
			continue
		}
		flags = append(flags, a)
		name := strings.TrimLeft(a, "-")
		if strings.Contains(name, "=") {
			continue
		}
		if f := fs.Lookup(name); f != nil {
			if b, ok := f.Value.(interface{ IsBoolFlag() bool }); (!ok || !b.IsBoolFlag()) && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		}
	}
	return append(append(flags, "--"), pos...)
}
