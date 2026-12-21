package nodert

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"vpanel/internal/execx"
)

// ---- a project's folder ----

const (
	// Modules is where a project's packages are, inside its folder.
	Modules = "node_modules"
	// oldModules keeps the previous packages while new ones are installed.
	oldModules = ".node_modules.vpanel-old"
	cacheDir   = ".cache"

	codeCountMax = 1000
	maxManifest  = 1 << 20
	maxScripts   = 100
)

// Code is what a project's folder holds, for the steps on its page and for
// installing its packages.
type Code struct {
	// Files: entries in the folder besides node_modules and folders that
	// hold no file (at most codeCountMax).
	Files int `json:"files"`
	// Manifest: package.json is there and can be read.
	Manifest bool `json:"manifest"`
	// Scripts: the names under "scripts" in package.json.
	Scripts []string `json:"scripts"`
	// Deps: how many packages package.json asks for at run time.
	Deps int `json:"deps"`
	// Lock: "package-lock.json", "npm-shrinkwrap.json", "pnpm-lock.yaml",
	// "yarn.lock" or "".
	Lock string `json:"lock"`
	// Modules: the packages are there (node_modules, or Yarn's .pnp.cjs).
	Modules bool `json:"modules"`
	// Engines: the Node.js versions the project says it needs.
	Engines string `json:"engines"`
	// Entry: the file the app starts from; "" when it cannot be told.
	Entry      string `json:"entry"`
	EntryFound bool   `json:"entry_found"`

	packageManager string // "pnpm@10.1.0", from package.json
}

// HasScript reports whether package.json has the script.
func (c Code) HasScript(name string) bool {
	for _, s := range c.Scripts {
		if s == name {
			return true
		}
	}
	return false
}

// NeedsInstall: the project uses packages and they are not there.
func (c Code) NeedsInstall() bool { return c.Deps > 0 && !c.Modules }

// Inspect reads a project folder. args is the command after node ("server.js"),
// or nil when the project runs a script of package.json. The folder belongs
// to the project's user: everything is read through an os.Root, so a link
// planted in it leads nowhere.
func Inspect(dir string, args []string) Code {
	c := Code{Scripts: []string{}}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return c
	}
	defer root.Close()
	if d, err := root.Open("."); err == nil {
		for c.Files < codeCountMax {
			ents, err := d.ReadDir(64)
			for _, e := range ents {
				switch e.Name() {
				case Modules, oldModules, cacheDir:
					continue
				}
				// The folders the panel makes for the app to write are not
				// code until something is put in them.
				if e.IsDir() && emptyTree(root, e.Name(), 4) {
					continue
				}
				if c.Files < codeCountMax {
					c.Files++
				}
			}
			if err != nil {
				break
			}
		}
		d.Close()
	}
	has := func(p string) bool { _, err := root.Stat(p); return err == nil }
	for _, l := range []string{"pnpm-lock.yaml", "yarn.lock", "npm-shrinkwrap.json", "package-lock.json"} {
		if has(l) {
			c.Lock = l
		}
	}
	c.Modules = (has(Modules) && !emptyTree(root, Modules, 1)) || has(".pnp.cjs")
	c.readManifest(root)
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		p := path.Clean(args[0])
		if !path.IsAbs(p) && p != ".." && !strings.HasPrefix(p, "../") {
			c.Entry = p
			c.EntryFound = has(p) || has(p+".js")
		}
	}
	return c
}

func (c *Code) readManifest(root *os.Root) {
	// Its type first: opening a pipe planted here would wait forever.
	if fi, err := root.Stat("package.json"); err != nil || !fi.Mode().IsRegular() || fi.Size() > maxManifest {
		return
	}
	f, err := root.Open("package.json")
	if err != nil {
		return
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxManifest))
	if err != nil {
		return
	}
	var top map[string]json.RawMessage
	if json.Unmarshal([]byte(strings.TrimPrefix(string(b), "\ufeff")), &top) != nil {
		return
	}
	c.Manifest = true
	// Field by field: one of an unexpected type does not hide the others.
	var scripts, deps map[string]any
	_ = json.Unmarshal(top["scripts"], &scripts)
	_ = json.Unmarshal(top["dependencies"], &deps)
	for name := range scripts {
		c.Scripts = append(c.Scripts, name)
	}
	sort.Strings(c.Scripts)
	if len(c.Scripts) > maxScripts {
		c.Scripts = c.Scripts[:maxScripts]
	}
	c.Deps = len(deps)
	var engines struct {
		Node string `json:"node"`
	}
	if json.Unmarshal(top["engines"], &engines) == nil && len(engines.Node) <= 100 {
		c.Engines = engines.Node
	}
	_ = json.Unmarshal(top["packageManager"], &c.packageManager)
}

// emptyTree: p holds nothing, or only folders that hold nothing.
func emptyTree(root *os.Root, p string, depth int) bool {
	f, err := root.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	ents, err := f.ReadDir(8)
	if err != nil && err != io.EOF {
		return false
	}
	for _, e := range ents {
		if !e.IsDir() || depth <= 1 || !emptyTree(root, p+"/"+e.Name(), depth-1) {
			return false
		}
	}
	return len(ents) < 8
}

// ---- installing packages ----

// Project is what installing a project's packages needs.
type Project struct {
	User string // the project's system account
	Dir  string // its folder, on disk
	Node string // major version
	// NoScripts: do not run the packages' install scripts.
	NoScripts bool
}

var reManager = regexp.MustCompile(`^(npm|pnpm|yarn)@([0-9]+)(\.[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.]+)?$`)

// installCommand picks the package manager by the project's lock file and
// returns the command, without the packages only needed to build the project
// (devDependencies): the project is built before it is uploaded.
func installCommand(c Code, noScripts bool) []string {
	var cmd []string
	mm := reManager.FindStringSubmatch(c.packageManager)
	version := func(name, fallback string) string {
		if mm != nil && mm[1] == name {
			return mm[2] + mm[3]
		}
		return fallback
	}
	switch c.Lock {
	case "pnpm-lock.yaml":
		cmd = []string{"npm", "exec", "--yes", "--package=pnpm@" + version("pnpm", "latest"), "--",
			"pnpm", "install", "--prod", "--frozen-lockfile"}
	case "yarn.lock":
		if mm != nil && mm[1] == "yarn" && mm[2] != "1" {
			// Yarn 2 and later has no such options: its scripts are turned
			// off by a variable (see Prepare).
			return []string{"npm", "exec", "--yes", "--package=@yarnpkg/cli-dist@" + version("yarn", ""), "--",
				"yarn", "install", "--immutable"}
		}
		cmd = []string{"npm", "exec", "--yes", "--package=yarn@" + version("yarn", "1.22.22"), "--",
			"yarn", "install", "--production", "--frozen-lockfile", "--non-interactive"}
	case "":
		cmd = []string{"npm", "install", "--omit=dev", "--no-package-lock"}
	default:
		cmd = []string{"npm", "ci", "--omit=dev"}
	}
	if noScripts {
		cmd = append(cmd, "--ignore-scripts")
	}
	return cmd
}

// userArgs: what a command run as the project's user may touch.
func (m *Manager) userArgs(p Project) []string {
	cache := path.Join(p.Dir, cacheDir)
	home := path.Join(m.Dir, p.Node)
	a := []string{
		"--wait", "--pipe", "--collect", "--quiet", "--service-type=exec",
		"--description", "VPanel: Node.js packages for " + p.User,
		"--uid=" + p.User, "--gid=" + p.User,
		"--working-directory=" + p.Dir,
		"-p", "ProtectSystem=strict",
		"-p", "ReadWritePaths=" + p.Dir,
		"-p", "ProtectHome=yes", "-p", "PrivateTmp=yes", "-p", "PrivateDevices=yes",
		"-p", "NoNewPrivileges=yes", "-p", "ProtectKernelTunables=yes", "-p", "ProtectKernelModules=yes",
		"-p", "ProtectControlGroups=yes", "-p", "RestrictSUIDSGID=yes", "-p", "LockPersonality=yes",
		"-p", "CapabilityBoundingSet=", "-p", "Nice=10", "-p", "MemoryMax=2G", "-p", "OOMScoreAdjust=500",
		// Ends before the panel stops waiting for it (core: 30 minutes).
		"-p", "RuntimeMaxSec=1740",
		"-E", "PATH=" + path.Join(home, "bin") + ":/usr/local/bin:/usr/bin:/bin",
		"-E", "HOME=" + cache,
		"-E", "NODE_ENV=production",
		"-E", "CI=1",
		"-E", "npm_config_cache=" + path.Join(cache, "npm"),
		// Native code is built against the headers that came with Node.js.
		"-E", "npm_config_nodedir=" + home,
		"-E", "npm_config_update_notifier=false",
		"-E", "npm_config_fund=false",
		"-E", "npm_config_audit=false",
	}
	if p.NoScripts {
		a = append(a, "-E", "YARN_ENABLE_SCRIPTS=0")
	}
	return a
}

func (m *Manager) asUser(ctx context.Context, log Log, p Project, prog string, args ...string) error {
	if m.Dry {
		return nil
	}
	a := append(m.userArgs(p), prog)
	return m.Run.RunStream(ctx, execx.Stream{Stdout: log, Stderr: log}, "systemd-run", append(a, args...)...)
}

// Prepare installs a project's packages into its node_modules. The previous
// ones come back if that fails, so the app can still be restarted.
func (m *Manager) Prepare(ctx context.Context, log Log, p Project) error {
	if !ValidMajor(p.Node) {
		return fmt.Errorf("phiên bản Node.js không hợp lệ: %q", p.Node)
	}
	if m.Full(p.Node) == "" && !m.Dry {
		return fmt.Errorf("chưa cài Node.js %s: cài trong Ứng dụng → Node.js trước", p.Node)
	}
	c := Inspect(p.Dir, nil)
	if !c.Manifest {
		return errors.New("không thấy package.json hợp lệ trong thư mục code")
	}
	cmd := installCommand(c, p.NoScripts)
	old, modules := path.Join(p.Dir, oldModules), path.Join(p.Dir, Modules)
	// An earlier install was cut off (a restart of the VPS): what it set
	// aside is the last set known to work.
	if exists(old) {
		if err := m.asUser(ctx, log, p, "/usr/bin/rm", "-rf", "--", modules); err != nil {
			return err
		}
		if err := m.asUser(ctx, log, p, "/usr/bin/mv", "-T", "--", old, modules); err != nil {
			return err
		}
	}
	had := exists(modules)
	if had {
		if err := m.asUser(ctx, log, p, "/usr/bin/mv", "-T", "--", modules, old); err != nil {
			return fmt.Errorf("cất node_modules cũ: %w", err)
		}
	}
	log.Printf("Node.js %s", m.Full(p.Node))
	log.Printf("$ %s", strings.Join(cmd, " "))
	err := m.asUser(ctx, log, p, path.Join(m.Dir, p.Node, "bin", cmd[0]), cmd[1:]...)

	// Tidied up also when the install was cancelled or ran out of time.
	bg := context.WithoutCancel(ctx)
	if err != nil {
		if _, lerr := exec.LookPath("make"); lerr != nil {
			log.Printf("Nếu lỗi ở trên là do gói phải biên dịch (node-gyp, make: not found): cài công cụ biên dịch bằng “apt-get install -y build-essential python3” trong Terminal rồi thử lại.")
		}
		if had {
			log.Printf("Trả lại node_modules cũ")
			if e := m.asUser(bg, log, p, "/usr/bin/rm", "-rf", "--", modules); e == nil {
				_ = m.asUser(bg, log, p, "/usr/bin/mv", "-T", "--", old, modules)
			}
		}
		err = fmt.Errorf("cài thư viện (%s): %w", strings.Join(cmd[:min(len(cmd), 2)], " "), err)
	} else if had {
		_ = m.asUser(bg, log, p, "/usr/bin/rm", "-rf", "--", old)
	}
	if exists(filepath.Join(p.Dir, cacheDir, "npm")) {
		_ = m.asUser(bg, log, p, "/usr/bin/rm", "-rf", "--", path.Join(p.Dir, cacheDir, "npm"))
	}
	return err
}
