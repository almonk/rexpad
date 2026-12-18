package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// The viewer pane's block ID is kept beside the list so `show` is idempotent
// and `hide` can close it.
func viewerPath(name string) string { return filepath.Join(stateDir(), name+".viewer") }

func viewerOpen(name string) (string, bool) {
	data, err := os.ReadFile(viewerPath(name))
	if err != nil {
		return "", false
	}
	id := strings.TrimSpace(string(data))
	if id == "" {
		return "", false
	}
	if err := exec.Command("rex", "block", "inspect", id).Run(); err != nil {
		return id, false
	}
	return id, true
}

// The Rex server starts the viewer in its own environment, not the caller's,
// so the settings that change how the viewer draws or where it finds the
// list go on its command line.
var viewerSettings = []string{"REXPAD_FONT", "REXPAD_FONT_BOLD", "REXPAD_SCALE", "XDG_STATE_HOME"}

func viewerCommand(self, name, theme string) []string {
	view := []string{self, "view", "--list", name, "--theme", theme}
	var settings []string
	for _, key := range viewerSettings {
		if value := os.Getenv(key); value != "" {
			settings = append(settings, key+"="+value)
		}
	}
	if len(settings) == 0 {
		return view
	}
	return slices.Concat([]string{"/usr/bin/env"}, settings, view)
}

type showOptions struct {
	split string
	ratio int
	stack bool // go under a list already open in the window, if there is one
	theme string
}

// showDefaults reads the defaults for show's flags from the environment, so a
// user can set them once for every agent.
func showDefaults() (ratio int, stack bool, err error) {
	ratio = 30
	if v := os.Getenv("REXPAD_RATIO"); v != "" {
		if ratio, err = strconv.Atoi(v); err != nil || ratio < 1 || ratio > 99 {
			return 0, false, fmt.Errorf("REXPAD_RATIO is %q; want a percentage from 1 to 99", v)
		}
	}
	if v := os.Getenv("REXPAD_STACK"); v != "" {
		if stack, err = strconv.ParseBool(v); err != nil {
			return 0, false, fmt.Errorf("REXPAD_STACK is %q; want 1 or 0", v)
		}
	}
	return ratio, stack, nil
}

// stackAnchor finds the last viewer pane already open in the caller's window,
// so lists from several agents share one column instead of each taking a slice
// of the window's width. It returns "" if there is none or Rex can't say.
func stackAnchor() string {
	files, _ := filepath.Glob(filepath.Join(stateDir(), "*.viewer"))
	viewers := map[string]bool{}
	for _, f := range files {
		if data, err := os.ReadFile(f); err == nil {
			viewers[strings.TrimSpace(string(data))] = true
		}
	}
	if len(viewers) == 0 {
		return ""
	}
	// Without an argument, Rex inspects the window that holds $REX_BLOCK.
	out, err := exec.Command("rex", "window", "inspect", "--json").Output()
	if err != nil {
		return ""
	}
	var window struct {
		Layers []struct {
			Kind   string `json:"kind"`
			Blocks []struct {
				ID string `json:"block_id"`
			} `json:"blocks"`
		} `json:"layers"`
	}
	if json.Unmarshal(out, &window) != nil {
		return ""
	}
	anchor := ""
	for _, layer := range window.Layers {
		if layer.Kind != "tiled" {
			continue
		}
		for _, b := range layer.Blocks {
			if viewers[b.ID] {
				anchor = b.ID
			}
		}
	}
	return anchor
}

func showPane(name string, opt showOptions) error {
	if id, ok := viewerOpen(name); ok {
		fmt.Println(id)
		return nil
	}
	if _, err := exec.LookPath("rex"); err != nil || os.Getenv("REX_SERVER") == "" {
		return errors.New("not running inside Rex; run `rexpad view` in a terminal that supports the kitty graphics protocol")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	anchor := os.Getenv("REX_BLOCK")
	if opt.stack && anchor != "" {
		if v := stackAnchor(); v != "" {
			anchor, opt.split, opt.ratio = v, "below", 50
		}
	}
	args := []string{"split", "--focus=false", "--split", opt.split, "--ratio", strconv.Itoa(opt.ratio),
		"--shell=none", "--label", "Todo"}
	if anchor != "" {
		args = append(args, "-b", anchor)
	}
	args = append(args, "--")
	args = append(args, viewerCommand(self, name, opt.theme)...)
	cmd := exec.Command("rex", args...)
	cmd.Stderr = os.Stderr
	outBytes, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("rex split: %w", err)
	}
	lines := strings.Fields(strings.TrimSpace(string(outBytes)))
	if len(lines) == 0 {
		return errors.New("rex split printed no block ID")
	}
	id := lines[len(lines)-1]
	// rex split doesn't apply --ratio yet (the split lands at 50/50), but a
	// move does, so re-place the new pane beside its anchor at the ratio.
	if anchor != "" {
		_ = exec.Command("rex", "block", "move", id, opt.split, anchor, "--ratio", strconv.Itoa(opt.ratio)).Run()
	}
	if err := os.MkdirAll(stateDir(), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(viewerPath(name), []byte(id+"\n"), 0o644); err != nil {
		return err
	}
	fmt.Println(id)
	return nil
}

func hidePane(name string) error {
	id, ok := viewerOpen(name)
	os.Remove(viewerPath(name))
	if !ok {
		return nil
	}
	return exec.Command("rex", "block", "close", id).Run()
}
