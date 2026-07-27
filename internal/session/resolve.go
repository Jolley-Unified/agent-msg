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

	children, err := childMap()
	if err != nil {
		return nil, ErrNoSession
	}

	frontier := children[pid]
	for depth := 0; depth < maxWalkDepth && len(frontier) > 0; depth++ {
		var next []int
		for _, child := range frontier {
			if sess, err := s.ByPID(child); err == nil {
				return sess, nil
			}
			next = append(next, children[child]...)
		}
		frontier = next
	}
	return nil, ErrNoSession
}

// childMap returns a parent-pid to child-pids index of the current process table.
//
// One ps invocation builds the whole index, so a descendant walk costs a single
// subprocess no matter how many pids it visits.
func childMap() (map[int][]int, error) {
	out, err := exec.Command("ps", "-Ao", "pid=,ppid=").Output()
	if err != nil {
		return nil, err
	}
	children := make(map[int][]int)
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
	}
	return children, scanner.Err()
}
