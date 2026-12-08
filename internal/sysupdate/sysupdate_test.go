package sysupdate

import "testing"

const sample = `NOTE: This is only a simulation!
Reading package lists...
Building dependency tree...
Calculating upgrade...
The following NEW packages will be installed:
  linux-image-6.8.0-151-generic
Inst libssl3t64 [3.0.13-0ubuntu3.4] (3.0.13-0ubuntu3.5 Ubuntu:24.04/noble-updates, Ubuntu:24.04/noble-security [amd64])
Inst linux-image-6.8.0-151-generic (6.8.0-151.161 Ubuntu:24.04/noble-updates, Ubuntu:24.04/noble-security [amd64])
Inst vim-common [2:9.1.0016-1ubuntu7.8] (2:9.1.0016-1ubuntu7.9 Ubuntu:24.04/noble-updates [all])
Inst mariadb-server [1:12.3.3+maria~ubu2404] (1:12.3.4+maria~ubu2404 mariadb.org:12.3/noble [amd64]) []
Remv linux-image-6.8.0-31-generic [6.8.0-31.31]
Conf libssl3t64 (3.0.13-0ubuntu3.5 Ubuntu:24.04/noble-updates, Ubuntu:24.04/noble-security [amd64])
`

func TestParseSimulation(t *testing.T) {
	pkgs, rem := ParseSimulation(sample)
	if len(pkgs) != 4 || len(rem) != 1 || rem[0] != "linux-image-6.8.0-31-generic" {
		t.Fatalf("%+v %v", pkgs, rem)
	}
	// Security first, then by name.
	if pkgs[0].Name != "libssl3t64" || !pkgs[0].Security || pkgs[0].Current != "3.0.13-0ubuntu3.4" ||
		pkgs[0].Candidate != "3.0.13-0ubuntu3.5" || pkgs[0].Origin != "noble-updates, noble-security" {
		t.Fatalf("libssl: %+v", pkgs[0])
	}
	if pkgs[1].Name != "linux-image-6.8.0-151-generic" || pkgs[1].Current != "" || !pkgs[1].Security {
		t.Fatalf("new kernel: %+v", pkgs[1])
	}
	for _, p := range pkgs[2:] {
		if p.Security {
			t.Errorf("%s is not a security update", p.Name)
		}
	}
	if pkgs[2].Name != "mariadb-server" || pkgs[2].Origin != "noble" || pkgs[2].Candidate != "1:12.3.4+maria~ubu2404" {
		t.Errorf("third-party: %+v", pkgs[2])
	}
	if p, r := ParseSimulation("0 upgraded, 0 newly installed, 0 to remove"); len(p) != 0 || len(r) != 0 || p == nil {
		t.Fatal("nothing to do")
	}
}

func TestLess(t *testing.T) {
	if !less([4]int{6, 8, 0, 31}, [4]int{6, 8, 0, 151}) || less([4]int{6, 8, 0, 151}, [4]int{6, 8, 0, 31}) {
		t.Fatal("kernel order")
	}
}
