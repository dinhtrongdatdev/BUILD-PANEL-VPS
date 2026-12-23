// Command testapp is the Go application the integration test uploads to the
// panel. It reports who it runs as and lets the test probe what the sandbox
// allows.
package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sync/atomic"
	"time"
)

// version is set at build time so the test can tell releases apart.
var version = "dev"

func try(err error) string {
	if err != nil {
		return "denied: " + err.Error()
	}
	return "ok"
}

func main() {
	port := os.Getenv("PORT")
	wd, _ := os.Getwd()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "testapp %s uid=%d wd=%s GREETING=%s GOMEMLIMIT=%s\n",
			version, os.Getuid(), wd, os.Getenv("GREETING"), os.Getenv("GOMEMLIMIT"))
	})
	// Writing in the working directory (the project's data dir) must work.
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Second)
		fmt.Fprintln(w, "slow")
	})
	// Another answer each time: shows whether nginx kept one.
	var asked atomic.Int64
	mux.HandleFunc("/api/count", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "asked %d\n", asked.Add(1))
	})
	mux.HandleFunc("/api/port", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "port %s\n", port)
	})
	mux.HandleFunc("/write", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, try(os.WriteFile("probe.txt", []byte("x"), 0o600)))
	})
	// Writing or reading anywhere given by ?path= lets the test check the sandbox.
	mux.HandleFunc("/write-at", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, try(os.WriteFile(r.URL.Query().Get("path"), []byte("x"), 0o600)))
	})
	mux.HandleFunc("/read", func(w http.ResponseWriter, r *http.Request) {
		_, err := os.ReadFile(r.URL.Query().Get("path"))
		fmt.Fprintln(w, try(err))
	})
	// What a taken-over application would do, for the compromise checks:
	// start another program, open a backdoor port.
	mux.HandleFunc("/spawn", func(w http.ResponseWriter, r *http.Request) {
		cmd := exec.Command("/bin/sleep", "600")
		fmt.Fprintln(w, try(cmd.Start()))
	})
	mux.HandleFunc("/listen", func(w http.ResponseWriter, r *http.Request) {
		l, err := net.Listen("tcp", "127.0.0.1:"+r.URL.Query().Get("port"))
		if err == nil {
			go func() {
				for {
					c, err := l.Accept()
					if err != nil {
						return
					}
					c.Close()
				}
			}()
		}
		fmt.Fprintln(w, try(err))
	})
	mux.HandleFunc("/crash", func(w http.ResponseWriter, r *http.Request) {
		fmt.Println("testapp crashing on request")
		os.Exit(3)
	})
	fmt.Printf("testapp %s listening on 127.0.0.1:%s\n", version, port)
	if err := http.ListenAndServe("127.0.0.1:"+port, mux); err != nil {
		fmt.Fprintln(os.Stderr, "testapp:", err)
		os.Exit(1)
	}
}
