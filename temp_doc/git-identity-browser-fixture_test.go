package main

import (
  "net"
  "net/http"
  "testing"
  "time"
)

func TestDisposableGitIdentityBrowserFixture(t *testing.T) {
  t.Setenv("KLM_DEV_SYNTHETIC_GIT_IDENTITIES", "1")
  a, _ := sqliteAutomationApp(t)
  mux := http.NewServeMux()
  a.projectGitIdentityRoutes(mux, projectGitIdentityVerifierForBuild())
  listener, err := net.Listen("tcp", "127.0.0.1:19451")
  if err != nil { t.Fatal(err) }
  defer listener.Close()
  handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
    w.Header().Set("Access-Control-Allow-Origin", "http://127.0.0.1:19452")
    w.Header().Set("Access-Control-Allow-Credentials", "true")
    w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-KLM-Read-Contract, X-KLM-CSRF")
    w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
    if r.Method == http.MethodOptions { w.WriteHeader(204); return }
    mux.ServeHTTP(w,r)
  })
  server := &http.Server{Handler: handler}
  defer server.Close()
  go server.Serve(listener)
  t.Log("fixture ready")
  time.Sleep(8*time.Minute)
}
