package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

func dashboard() {
	input := bufio.NewScanner(os.Stdin)
	interactive := must(os.Stdout.Stat()).Mode()&os.ModeCharDevice != 0
	message := ""
	page := 0
	for {
		reconcile()
		items := list(false)
		if interactive {
			fmt.Print("\033[2J\033[H")
		}
		running, done, passed := 0, 0, 0
		for _, m := range items {
			if m["Finished"] == float64(0) {
				running++
			}
			if m["Review"] == "pass" {
				passed++
			}
			if m["Review"] != "" {
				done++
			}
		}
		page = min(page, max(0, (len(items)-1)/12))
		fmt.Printf("RELAYFINCH   Active %d   Reviewed %d   Passed %d   Page %d/%d\n", running, done, passed, page+1, max(1, (len(items)+11)/12))
		fmt.Println("TASK                  TYPE        STATE          ELAPSED   TOKENS    REVIEW")
		for i := len(items) - 1 - page*12; i >= max(0, len(items)-(page+1)*12); i-- {
			m := items[i]
			end := int64(m["Finished"].(float64))
			if end == 0 {
				end = now()
			}
			tokens := "?"
			if n, ok := sub(m, "Usage")["totalTokens"].(float64); ok {
				tokens = fmt.Sprintf("%.0f", n)
			}
			fmt.Printf("%-21s %-11s %-14s %-9s %-9s %s\n", str(m, "ID"), str(m, "Template"), str(m, "State"), seconds(int(end)-int(m["Created"].(float64))).String(), tokens, str(m, "Review"))
		}
		fmt.Println(time.Now().Format("15:04:05"), " Enter refresh | n/p page | ID details | stop ID | repair ID instructions | q quit")
		if message != "" {
			fmt.Println(message)
			message = ""
		}
		if !input.Scan() {
			check(input.Err())
			return
		}
		line := input.Text()
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if fields[0] == "q" {
			return
		}
		if fields[0] == "n" {
			page++
			continue
		}
		if fields[0] == "p" {
			page = max(0, page-1)
			continue
		}
		id := fields[0]
		if len(fields) > 1 {
			id = fields[1]
		}
		t := find(db, "id=?", id)
		if t == nil {
			message = "Unknown task"
			continue
		}
		var args []string
		switch {
		case len(fields) == 1:
			message = encode(t)
			continue
		case fields[0] == "stop" && len(fields) == 2:
			args = []string{"interrupt", id}
		case fields[0] == "repair" && len(fields) > 2 && t.Finished != 0 && t.Thread != "":
			args = []string{"send", t.Thread, "--parent-task", id, "--request-id", uid()}
			if t.Template == "" && t.Permission == "workspace-write" {
				args = append(args, "--write")
			}
		default:
			message = "Invalid command"
			continue
		}
		fmt.Printf("Confirm %s %s (yes)? ", fields[0], id)
		if !input.Scan() || input.Text() != "yes" {
			continue
		}
		c := exec.Command(exe, args...)
		if fields[0] == "repair" {
			c.Stdin = strings.NewReader(strings.TrimSpace(strings.SplitN(line, id, 2)[1]))
		}
		b, err := c.CombinedOutput()
		message = string(b)
		if err != nil {
			message += err.Error()
		}
	}
}
