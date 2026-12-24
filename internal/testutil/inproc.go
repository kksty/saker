package testutil

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

var (
	hosts       sync.Map
	hostSeq     atomic.Int64
	installOnce sync.Once
)

func init() { Install() }

func Install() {
	installOnce.Do(func() {
		base, ok := http.DefaultTransport.(*http.Transport)
		if !ok {
			return
		}
		tr := base.Clone()
		tr.DialContext = newRetryDialContext(tr.DialContext)
		http.DefaultTransport = inProcessTransport{base: tr}
	})
}

func NewServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	name := fmt.Sprintf("inproc-%d.test", hostSeq.Add(1))
	hosts.Store(name, h)
	t.Cleanup(func() { hosts.Delete(name) })
	srv := httptest.NewUnstartedServer(h)
	srv.URL = "http://" + name
	return srv
}

func NewServerFunc(t *testing.T, h func(http.ResponseWriter, *http.Request)) *httptest.Server {
	t.Helper()
	return NewServer(t, http.HandlerFunc(h))
}

func Client(t *testing.T, h http.Handler) *http.Client {
	t.Helper()
	name := fmt.Sprintf("inproc-%d.test", hostSeq.Add(1))
	hosts.Store(name, h)
	t.Cleanup(func() { hosts.Delete(name) })
	return &http.Client{Transport: inProcessTransport{base: http.DefaultTransport, only: name}}
}

type inProcessTransport struct {
	base http.RoundTripper
	only string
}

func (tr inProcessTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	host := req.URL.Hostname()
	if tr.only != "" && host != tr.only {
		return tr.base.RoundTrip(req)
	}
	if h, ok := hosts.Load(host); ok {
		rec := httptest.NewRecorder()
		h.(http.Handler).ServeHTTP(rec, req)
		return rec.Result(), nil
	}
	return tr.base.RoundTrip(req)
}
