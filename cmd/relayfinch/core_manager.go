package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

type coreState struct {
	Legacy                      map[string]string
	Active, Previous, Candidate coreBuild
	// Trying is persisted before starting a candidate. Until promotion, Active
	// remains the only committed choice after an interrupted health check.
	Trying bool
}

func loadCore() (s coreState) {
	if root == "" {
		return s
	}
	readCore(corePath("state.json"), &s)
	return s
}
func (s coreState) save()           { saveCore(corePath("state.json"), s) }
func (s coreState) installed() bool { return s.Active.Archive != "" }

func coreStatus() obj {
	s := loadCore()
	n, known := coreActivity()
	info := obj{"installed": s.installed(), "active": s.Active, "previous": s.Previous, "candidate": s.Candidate, "switch_pending": s.Trying, "activity_known": known, "running": false}
	info["host_job_bound"] = boundCoreJob()
	if known {
		info["active_tasks"] = n
	}
	if ep, ok := readEndpoint(); ok {
		info["running"] = true
		info["pid"] = ep.PID
		info["build"] = ep.Build
	}
	return info
}

func stopCore() {
	if ep, ok := readEndpoint(); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		_, err := ep.call(ctx, coreRequest{Action: "stop"})
		if err != nil {
			if err.Error() == "core_not_idle" {
				panic("core_not_idle")
			}
			panic("core_stop_unconfirmed")
		}
	}
	f := coreLock("instance", 7*time.Second)
	require(f != nil, "core_stop_unconfirmed")
	f.Close()
}
func checkCoreHealth(b coreBuild) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	ep := ensureCore(ctx, b.verified(), workspace)
	reply, err := ep.call(ctx, coreRequest{Action: "ping"})
	require(err == nil && string(reply.Data) == "true" && ep.Build.Commit != nil && *ep.Build.Commit == b.Commit, "core_health_failed")
}

func recoverSwitch(s *coreState) {
	if !s.Trying {
		return
	}
	stopCore()
	if s.installed() {
		checkCoreHealth(s.Active)
	}
	s.Trying = false
	s.save()
}

func switchCore(s *coreState, target coreBuild) {
	reservation := coreLock("reservation", 0)
	require(reservation != nil, "core_dispatch_in_progress")
	defer reservation.Close()
	n, known := coreActivity()
	require(known && n == 0, "core_not_idle")
	target.verified()
	_, live := readEndpoint()
	stopCore()
	s.Trying = true
	s.save()
	defer func() {
		if failure := recover(); failure != nil {
			recoverSwitch(s)
			panic("core_switch_failed_restored")
		}
	}()
	checkCoreHealth(target)
	if !live {
		stopCore()
	}
	next := coreState{Active: target, Previous: s.Active, Legacy: s.Legacy}
	next.save()
	*s = next
}

func managerCommand(args []string) {
	require(len(args) > 0, "core_command_required")
	action := args[0]
	if action == "check" {
		require(len(args) == 1, "invalid_arguments")
		c := findMain(githubCandidate)
		s := loadCore()
		printJSON(obj{"main": c, "active": s.Active, "same_commit": s.installed() && s.Active.Commit == c.Commit})
		return
	}
	if action == "status" || action == "doctor" {
		require(len(args) == 1, "invalid_arguments")
		info := coreStatus()
		if action == "doctor" {
			s := loadCore()
			if s.installed() {
				s.Active.checkCompatibility()
			}
		}
		printJSON(info)
		return
	}
	if action == "inspect" {
		require(len(args) == 3, "expected_archive_and_sha256")
		b, _ := unpackCore(args[1], args[2])
		printJSON(obj{"candidate": b, "installed": loadCore().Active})
		return
	}
	require(action == "install" || action == "update" || action == "rollback" || action == "stop" || action == "start" || action == "recover" || action == "apply", "unknown_core_command")
	initCoreDir()
	update := coreLock("update", 0)
	require(update != nil, "core_update_in_progress")
	defer update.Close()
	s := loadCore()
	if action == "stop" || action == "recover" || action == "start" {
		require(len(args) == 1, "invalid_arguments")
		defer coreGate().Close()
		if action == "start" {
			require(s.installed() && !s.Trying, "core_not_ready")
			checkCoreHealth(s.Active)
		} else if action == "stop" {
			stopCore()
		} else {
			recoverSwitch(&s)
		}
		printJSON(coreStatus())
		return
	}
	require(!s.Trying, "core_recovery_required")
	target := s.Candidate
	switch action {
	case "install", "update":
		require(len(args) == 3, "expected_archive_and_sha256")
		require(s.installed() == (action == "update"), "wrong_core_install_state")
		var b coreBuild
		var files map[string][]byte
		if args[1] == "--main" {
			b, files = downloadMain(githubCandidate, args[2])
		} else {
			b, files = unpackCore(args[1], args[2])
		}
		if ep, ok := readEndpoint(); ok {
			require(s.installed() && ep.Build.SHA256 != nil && *ep.Build.SHA256 == s.Active.SHA256, "unknown_running_core")
		}
		s.Candidate = coreBuild{}
		s.save()
		target = stageCore(b, files, s.Active.Archive, s.Previous.Archive)
		report, err := checkCoreVersion(context.Background(), target.verified(), workspace, root, target.Version)
		require(err == nil && report["passed"] == true, "core_offline_check_failed")
		target.verified()
		s.Candidate = target
		s.save()
	case "rollback":
		require(len(args) == 1, "invalid_arguments")
		target = s.Previous
	case "apply":
		require(len(args) == 1, "invalid_arguments")
	}
	require(target.Archive != "", "no_core_candidate")
	defer coreGate().Close()
	n, known := coreActivity()
	if !known || n != 0 {
		printJSON(obj{"state": "deferred", "activity_known": known, "active_tasks": n, "target": target})
		return
	}
	if !s.installed() {
		prepareResources(must(os.Executable()))
		s.Legacy = legacyChecks()
	}
	switchCore(&s, target)
	printJSON(coreStatus())
}

func managedCall(ctx context.Context, req coreRequest) (obj, error) {
	defer coreGate().Close()
	s := loadCore()
	require(s.installed() && !s.Trying, "core_recovery_required")
	ep := readyCore(ctx, s, req.Workspace)
	reply, err := ep.call(ctx, req)
	if err != nil {
		return nil, err
	}
	var data obj
	check(json.Unmarshal(reply.Data, &data))
	return data, nil
}

// Only startup failures are eligible for automatic rollback. Once a request
// may have reached the service, the caller must reconcile its original ID.
func readyCore(ctx context.Context, s coreState, dir string) (ep coreEndpoint) {
	defer func() {
		if cause := recover(); cause != nil {
			if s.Previous.Archive == "" || ctx.Err() != nil || cause == "core_job_bound" {
				panic(cause)
			}
			update := coreLock("update", 0)
			if update == nil {
				panic(cause)
			}
			defer update.Close()
			switchCore(&s, s.Previous)
			panic("core_rolled_back_not_accepted")
		}
	}()
	ep = ensureCore(ctx, s.Active.verified(), dir)
	health, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	reply, err := ep.call(health, coreRequest{Action: "ping"})
	require(err == nil && string(reply.Data) == "true" && ep.Build.Commit != nil && *ep.Build.Commit == s.Active.Commit, "core_health_failed")
	return ep
}

func managerRoot() {
	if root == "" {
		root = filepath.Join(must(os.UserHomeDir()), ".relayfinch")
	}
}
