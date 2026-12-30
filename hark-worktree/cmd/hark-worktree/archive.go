package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
)

const (
	addedEvent   = "client:worktree-added"
	removedEvent = "client:worktree-removed"
	none         = "none"
)

// place is the payload of an addedEvent. Path is "none" for a branch without a worktree.
type place struct {
	Repository string `json:"repository"`
	Path       string `json:"path"`
	Branch     string `json:"branch"`
}

// removal is the payload of a removedEvent.
type removal struct {
	place
	Commit string `json:"commit"`
}

type owned struct {
	removal
	Owner      string `json:"owner"`
	registered bool
}

type looseEnd struct {
	place
	Owner      string   `json:"owner"`
	Unfinished []string `json:"unfinished"`
}

type report struct {
	SessionID string     `json:"sessionId"`
	Status    string     `json:"status"`
	Archived  []string   `json:"archived"`
	Removed   []owned    `json:"removed"`
	Left      []owned    `json:"left"`
	LooseEnds []looseEnd `json:"looseEnds"`
}

func connect() (*client.Client, error) {
	server, err := client.ServerAddress(os.Getenv)
	if err != nil {
		return nil, err
	}
	label := cmp.Or(os.Getenv("HARK_CLIENT"), "hark-worktree")
	return client.New(server, label, os.Getenv("HARK_SESSION_TOKEN"), os.Getenv("HARK_SERVER_TOKEN"))
}

// recordAdded comes before the change to git: an event without a worktree does no harm, as archive asks git what there
// is, but it wouldn't find a worktree without an event.
func recordAdded(session string, p place) error {
	c, err := connect()
	if err != nil {
		return err
	}
	if err := c.AppendEvent(context.Background(), session, addedEvent, p); err != nil {
		return fmt.Errorf("nothing changed, as the worktree can't be recorded on session %s: %w", session, err)
	}
	return nil
}

func cmdArchive(id string, stdout io.Writer) error {
	ctx := context.Background()
	if server, _ := client.ServerAddress(os.Getenv); client.IsURL(server) {
		return errors.New("archive needs the server's socket: over TCP, the worktrees may be on another machine")
	}
	// The variables of a git hook, such as GIT_DIR, would point every repository at the hook's own.
	vars, err := git("/", "rev-parse", "--local-env-vars")
	if err != nil {
		return err
	}
	for _, name := range strings.Fields(vars) {
		os.Unsetenv(name)
	}
	c, err := connect()
	if err != nil {
		return err
	}
	list, err := c.Sessions(ctx)
	if err != nil {
		return err
	}
	tree := treeOf(list, id)
	if len(tree) == 0 {
		return fmt.Errorf("session %s not found", id)
	}
	r := report{SessionID: id, Status: tree[0].Status, Archived: []string{}, Removed: []owned{}, Left: []owned{}, LooseEnds: busy(tree)}
	added, err := addedIn(ctx, c, tree)
	if err != nil {
		return err
	}
	roots, err := repositories(tree, added)
	if err != nil {
		return fmt.Errorf("nothing removed or archived: %w", err)
	}
	for _, root := range roots {
		found, ends, err := inspect(root, tree, added)
		if err != nil {
			return fmt.Errorf("nothing removed or archived: %s: %w", root, err)
		}
		r.Left, r.LooseEnds = append(r.Left, found...), append(r.LooseEnds, ends...)
	}
	err = r.finish(ctx, c)
	return errors.Join(err, json.NewEncoder(stdout).Encode(r))
}

func (r *report) finish(ctx context.Context, c *client.Client) error {
	if n := len(r.LooseEnds); n > 0 {
		return fmt.Errorf("nothing removed or archived: session %s has loose ends (%d)", r.SessionID, n)
	}
	for len(r.Left) > 0 {
		if err := remove(ctx, c, r.Left[0]); err != nil {
			return fmt.Errorf("session %s not archived, %d removed and %d left: branch %s in %s: %w; run it again once that is solved",
				r.SessionID, len(r.Removed), len(r.Left), r.Left[0].Branch, r.Left[0].Repository, err)
		}
		r.Removed, r.Left = append(r.Removed, r.Left[0]), r.Left[1:]
	}
	archived, err := c.Archive(ctx, r.SessionID)
	if err != nil {
		return fmt.Errorf("session %s not archived, %d removed and none left: %w", r.SessionID, len(r.Removed), err)
	}
	r.Status, r.Archived = archived.Status, archived.Archived
	return nil
}

// remove deletes the branch last: until then, the next run finds it and goes on from there.
func remove(ctx context.Context, c *client.Client, o owned) error {
	if o.registered {
		// Git looks for new files itself, but by the user's settings.
		if _, err := git(o.Repository, "-c", "status.showUntrackedFiles=normal", "worktree", "remove", o.Path); err != nil {
			return err
		}
	}
	if err := c.AppendEvent(ctx, o.Owner, removedEvent, o.removal); err != nil {
		return err
	}
	// Not git branch -d, which refuses a branch that was rebased before it landed. This deletes it only if it is still at
	// the commit that was checked.
	if _, err := git(o.Repository, "update-ref", "--no-deref", "-d", "refs/heads/"+o.Branch, o.Commit); err != nil {
		return err
	}
	_, err := git(o.Repository, "config", "--remove-section", "branch."+o.Branch)
	return err
}

// treeOf returns the session and all its descendants, the session first.
func treeOf(list []api.ListedSession, id string) []api.ListedSession {
	var tree []api.ListedSession
	for _, s := range list {
		if s.SessionID == id {
			tree = append(tree, s)
		}
	}
	for i := 0; i < len(tree); i++ {
		for _, s := range list {
			if s.SpawnedBy == tree[i].SessionID {
				tree = append(tree, s)
			}
		}
	}
	return tree
}

// busy goes by the rules of hark session archive.
func busy(tree []api.ListedSession) []looseEnd {
	ends := []looseEnd{}
	for i, s := range tree {
		if s.Archived || s.Status == "killed" {
			continue
		}
		var unfinished []string
		itself := i == 0 && os.Getenv("HARK_SESSION_TOKEN") != "" && os.Getenv("HARK_SESSION_ID") == s.SessionID
		if s.Status == "running" && !itself {
			unfinished = append(unfinished, "the session is running")
		}
		if s.Waiting > 0 {
			unfinished = append(unfinished, count(s.Waiting, "message")+" waiting for its next turn")
		}
		if unfinished != nil {
			ends = append(ends, looseEnd{place{none, none, none}, s.SessionID, unfinished})
		}
	}
	return ends
}

func count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return strconv.Itoa(n) + " " + what
}

func inTree(tree []api.ListedSession, id string) bool {
	return slices.ContainsFunc(tree, func(s api.ListedSession) bool { return s.SessionID == id })
}

type addition struct {
	place
	session string
}

// addedIn returns what was recorded on the sessions of the tree, the latest first.
func addedIn(ctx context.Context, c *client.Client, tree []api.ListedSession) ([]addition, error) {
	var added []addition
	err := c.Stream(ctx, "/events?type="+addedEvent, func(f client.Frame) error {
		var e struct {
			Data struct {
				SessionID string `json:"sessionId"`
				Payload   place  `json:"payload"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(f.Data), &e); err != nil {
			return fmt.Errorf("event %s: %w", f.ID, err)
		}
		if inTree(tree, e.Data.SessionID) {
			added = append(added, addition{e.Data.Payload, e.Data.SessionID})
		}
		return nil
	})
	slices.Reverse(added)
	return added, err
}

// repositories returns the main checkouts of the repositories that the events name, that their worktrees belong to, as
// one may have moved, and that the sessions' directories are in. It leaves out what no longer exists, but not what git
// can't open: there may be unfinished work in it.
func repositories(tree []api.ListedSession, added []addition) ([]string, error) {
	var roots []string
	add := func(root string) {
		if !slices.Contains(roots, root) {
			roots = append(roots, root)
		}
	}
	for _, a := range added {
		gone := missing(a.Repository)
		if !gone && !slices.Contains(roots, a.Repository) {
			root, err := repoRoot(a.Repository)
			// Git goes on to the directories above when it can't read a repository.
			if err == nil && real(root) != real(a.Repository) {
				err = errors.New("git finds " + root + " there")
			}
			if err != nil {
				return nil, fmt.Errorf("can't open the repository %s of branch %s: %w", a.Repository, a.Branch, err)
			}
			add(root)
		}
		if a.Path == none || missing(filepath.Join(a.Path, ".git")) {
			continue
		}
		root, err := repoRoot(a.Path)
		if err != nil && !gone {
			return nil, fmt.Errorf("can't open the worktree %s of branch %s: %w", a.Path, a.Branch, err)
		}
		if err == nil {
			add(root)
		}
	}
	for _, s := range tree {
		if missing(s.Cwd) {
			continue
		}
		root, err := repoRoot(s.Cwd)
		if err != nil && strings.Contains(err.Error(), "not a git repository") {
			continue
		}
		if err != nil {
			return nil, err
		}
		add(root)
	}
	slices.Sort(roots)
	return roots, nil
}

func missing(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// inspect finds the branches in a repository that the tree's sessions own, and what is unfinished in them. It changes
// nothing.
func inspect(root string, tree []api.ListedSession, added []addition) ([]owned, []looseEnd, error) {
	owners, err := branchOwners(root)
	if err != nil {
		return nil, nil, err
	}
	tips, err := branchTips(root)
	if err != nil {
		return nil, nil, err
	}
	all, err := checkouts(root)
	if err != nil {
		return nil, nil, err
	}
	var ends []looseEnd
	at := map[string][]checkout{}
	notes := map[string][]string{}
	for i, w := range all {
		if owners[w.branch] != "" {
			at[w.branch] = append(at[w.branch], w)
			continue
		}
		if i == 0 || missing(w.path) {
			continue
		}
		// A worktree that no longer has its branch checked out is still that branch's.
		was, session := addedAt(added, w.path)
		note := "HEAD is detached"
		if w.branch == "" {
			rebased, _ := currentBranch(w.path)
			was = cmp.Or(rebased, was, filepath.Base(w.path))
		} else {
			note = "it has branch " + w.branch + " checked out, which has no owner"
		}
		switch {
		case was == "" || was == w.branch:
		case owners[was] != "" && tips[was] != "":
			at[was] = append(at[was], w)
			notes[was] = append(notes[was], note)
		case tips[was] == "" && session != "":
			ends = append(ends, looseEnd{place{root, w.path, cmp.Or(w.branch, none)}, session, []string{note}})
		}
	}
	var branches []string
	for _, b := range slices.Sorted(maps.Keys(owners)) {
		if inTree(tree, owners[b]) && (tips[b] != "" || len(at[b]) > 0) {
			branches = append(branches, b)
		}
	}
	if len(branches) == 0 {
		return nil, ends, nil
	}
	base, err := baseBranch(root)
	if err != nil {
		return nil, nil, err
	}
	baseCommit := tips[base]
	if baseCommit == "" {
		if baseCommit, err = git(root, "rev-parse", "--verify", "-q", base+"^{commit}"); err != nil {
			return nil, nil, fmt.Errorf("no default branch %s", base)
		}
	}
	var found []owned
	for _, b := range branches {
		o := owned{removal{place{root, none, b}, tips[b]}, owners[b], len(at[b]) > 0}
		unfinished := notes[b]
		if o.registered {
			o.Path = at[b][0].path
			unfinished = append(unfinished, unfinishedIn(all, at[b])...)
		} else if i := slices.IndexFunc(added, func(a addition) bool { return a.Repository == root && a.Branch == b }); i >= 0 {
			o.Path = added[i].Path
			known := slices.ContainsFunc(all, func(w checkout) bool { return w.path == real(o.Path) })
			if o.Path != none && !known && !missing(o.Path) {
				unfinished = append(unfinished, "its folder is still there, but is no longer a worktree")
			}
		}
		if owners[base] != "" {
			// claim refuses the default branch, so this isn't the one that work lands on.
			unfinished = append(unfinished, "can't tell if it landed: "+base+" counts as the default branch, but is owned by session "+owners[base]+"; set hark.baseBranch")
		} else if o.Commit == "" {
			unfinished = append(unfinished, "the branch has no commit yet")
		} else if n, err := unlanded(root, baseCommit, o.Commit); err != nil {
			return nil, nil, err
		} else if n > 0 {
			unfinished = append(unfinished, count(n, "commit")+" not on "+base)
		}
		if unfinished != nil {
			ends = append(ends, looseEnd{o.place, o.Owner, unfinished})
		}
		found = append(found, o)
	}
	return found, ends, nil
}

func branchOwners(root string) (map[string]string, error) {
	out, err := git(root, "config", "--list", "-z")
	if err != nil {
		return nil, err
	}
	owners := map[string]string{}
	for _, entry := range strings.Split(out, "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		name, isBranch := strings.CutPrefix(key, "branch.")
		if name, isOwner := strings.CutSuffix(name, ".harksession"); isBranch && isOwner {
			owners[name] = value
		}
	}
	return owners, nil
}

func branchTips(root string) (map[string]string, error) {
	out, err := git(root, "for-each-ref", "--format=%(objectname) %(refname)", "refs/heads")
	if err != nil {
		return nil, err
	}
	tips := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		commit, ref, _ := strings.Cut(line, " ")
		tips[strings.TrimPrefix(ref, "refs/heads/")] = commit
	}
	return tips, nil
}

func addedAt(added []addition, path string) (branch, session string) {
	for _, a := range added {
		if real(a.Path) == path {
			return a.Branch, a.session
		}
	}
	return "", ""
}

// real is the path as git lists it.
func real(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

// unfinishedIn has what keeps a branch's worktrees, of all in the repository, from being removed.
func unfinishedIn(all, of []checkout) []string {
	var unfinished []string
	if len(of) > 1 {
		unfinished = append(unfinished, "the branch has "+count(len(of), "worktree"))
	}
	for _, w := range of {
		if w.path == all[0].path {
			unfinished = append(unfinished, "the branch is checked out in the main checkout, which is never touched")
			continue
		}
		if w.locked {
			unfinished = append(unfinished, strings.TrimSuffix("the worktree is locked: "+w.lockReason, ": "))
		}
		if missing(w.path) {
			continue
		}
		if out, err := git(w.path, "status", "--porcelain", "--untracked-files=normal", "--ignore-submodules=none"); err != nil {
			unfinished = append(unfinished, err.Error())
		} else if out != "" {
			unfinished = append(unfinished, count(strings.Count(out, "\n")+1, "uncommitted or untracked file"))
		}
		if out, err := git(w.path, "ls-files", "--stage"); err != nil {
			unfinished = append(unfinished, err.Error())
		} else if strings.Contains("\n"+out, "\n160000 ") {
			unfinished = append(unfinished, "the worktree has submodules, which git removes only by force")
		}
		for _, other := range all {
			if strings.HasPrefix(other.path, w.path+"/") {
				unfinished = append(unfinished, "the worktree "+other.path+" is inside it")
			}
		}
	}
	return unfinished
}

// unlanded counts the commits that are on base neither as themselves nor as an equal patch. git cherry skips merges.
func unlanded(root, base, tip string) (int, error) {
	merges, err := git(root, "rev-list", "--count", "--merges", base+".."+tip)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(merges)
	if err != nil {
		return 0, err
	}
	patches, err := git(root, "cherry", base, tip)
	return n + strings.Count("\n"+patches, "\n+"), err
}
