package session

import (
	"bufio"
	"os/exec"
	"strconv"
	"strings"
)

// maxWalkDepth bounds the descendant search. A pane's claude process is either the pane
// process itself or one shell level down; the extra levels are slack for wrappers.
const maxWalkDepth = 4

// maxAncestorDepth bounds the upward walk from a child process (such as agent-msg
// spawned by Claude Desktop's bash tool) to its enclosing Claude session.
const maxAncestorDepth = 8

// ForProcess returns the session belonging to pid, or to one of its descendants.
//
// When claude is the pane's own process — the common case, since tmux reports the
// command it launched — the pid joins directly. When claude was started from a shell
// inside the pane, tmux reports the shell's pid instead, so the search walks down.
func (s *Store) ForProcess(pid int) (*Session, error) {
	sess, err := s.ByPID(pid)
	if err == nil {
		return sess, nil
	}
	// A dead entry for this exact pid is a definitive answer; don't paper over it by
	// finding some unrelated descendant.
	if err == ErrDeadSession {
		return nil, err
	}

	children, _, err := readProcessLinks()
	if err != nil {
		return nil, ErrNoSession
	}
	if sess := s.searchDescendants(pid, children); sess != nil {
		return sess, nil
	}
	return nil, ErrNoSession
}

// ForAncestor returns the live session owning pid or its nearest ancestor process.
//
// Used when agent-msg runs outside tmux (such as inside Claude Desktop's bash tool) so
// sender identity resolves to the enclosing Claude session instead of borrowing the
// focused tmux pane.
func (s *Store) ForAncestor(pid int) (*Session, error) {
	if sess, err := s.ByPID(pid); err == nil {
		return sess, nil
	}
	_, parents, err := readProcessLinks()
	if err != nil {
		return nil, ErrNoSession
	}
	curr := pid
	for step := 0; step < maxAncestorDepth; step++ {
		parent, ok := parents[curr]
		if !ok || parent <= 1 || parent == curr {
			break
		}
		if sess, err := s.ByPID(parent); err == nil {
			return sess, nil
		}
		curr = parent
	}
	return nil, ErrNoSession
}

// BySessionID finds the live session with this id.
//
// The registry is keyed on pid, so this is a scan — but it is the join that lets a caller
// name a session by the id Claude Code already handed it, instead of reasoning about pids
// it has no business knowing.
func (s *Store) BySessionID(id string) (*Session, error) {
	if id == "" {
		return nil, ErrNoSession
	}
	sessions, err := s.All()
	if err != nil {
		return nil, err
	}
	for _, sess := range sessions {
		if sess.SessionID == id {
			return sess, nil
		}
	}
	return nil, ErrNoSession
}

// Index resolves many pids to their sessions in one pass.
//
// ForProcess answers one pid and may read the process table to do it. Calling it in a loop
// — once per tmux pane, say — repeats that whole-table read for every pid that isn't
// directly a session owner, which is most of them on a machine with many panes. This reads
// the registry once and the process table at most once, whatever the number of pids.
//
// Pids with no live session are absent from the result rather than mapped to nil.
func (s *Store) Index(pids []int) map[int]*Session {
	found := make(map[int]*Session, len(pids))

	var unresolved []int
	for _, pid := range pids {
		if sess, err := s.ByPID(pid); err == nil {
			found[pid] = sess
		} else if err == ErrNoSession {
			// A dead entry is a final answer for that pid; only a missing one is worth
			// a descendant search.
			unresolved = append(unresolved, pid)
		}
	}
	if len(unresolved) == 0 {
		return found
	}

	children, _, err := readProcessLinks()
	if err != nil {
		return found
	}
	for _, pid := range unresolved {
		if sess := s.searchDescendants(pid, children); sess != nil {
			found[pid] = sess
		}
	}
	return found
}

// searchDescendants walks down from pid looking for a process with a session entry.
func (s *Store) searchDescendants(pid int, children map[int][]int) *Session {
	frontier := children[pid]
	for depth := 0; depth < maxWalkDepth && len(frontier) > 0; depth++ {
		var next []int
		for _, child := range frontier {
			if sess, err := s.ByPID(child); err == nil {
				return sess
			}
			next = append(next, children[child]...)
		}
		frontier = next
	}
	return nil
}

// readProcessLinks builds both parent->children and child->parent maps from one ps
// invocation. Overridable in tests.
var readProcessLinks = func() (map[int][]int, map[int]int, error) {
	out, err := exec.Command("ps", "-Ao", "pid=,ppid=").Output()
	if err != nil {
		return nil, nil, err
	}
	children := make(map[int][]int)
	parents := make(map[int]int)
	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 2 {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		ppid, err2 := strconv.Atoi(fields[1])
		if err1 != nil || err2 != nil {
			continue
		}
		children[ppid] = append(children[ppid], pid)
		parents[pid] = ppid
	}
	return children, parents, scanner.Err()
}
