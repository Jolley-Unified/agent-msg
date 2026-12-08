package tmux

import (
	"bufio"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// process is one row of the process table: who started it and what it runs.
type process struct {
	parent  int
	command string
}

// isAgent reports whether this process is an interactive agent CLI that may spawn
// headless child agent runs without a pane of their own.
func (p process) isAgent() bool {
	base := filepath.Base(p.command)
	return base == "claude" || base == "agy"
}

// readProcesses is a variable so tests can hand PaneForPID a process table.
var readProcesses = func() (map[int]process, error) {
	out, err := exec.Command("ps", "-Ao", "pid=,ppid=,comm=").Output()
	if err != nil {
		return nil, err
	}
	return parseProcessTable(string(out)), nil
}

// parseProcessTable indexes `ps -Ao pid=,ppid=,comm=` output by pid. The command
// is the rest of the line, since a path to it may hold spaces.
func parseProcessTable(output string) map[int]process {
	table := make(map[int]process)
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 3 {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		parent, err2 := strconv.Atoi(fields[1])
		if err1 != nil || err2 != nil {
			continue
		}
		table[pid] = process{parent: parent, command: strings.Join(fields[2:], " ")}
	}
	return table
}
