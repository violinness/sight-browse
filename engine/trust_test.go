package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type stubTransport func(*http.Request) (*http.Response, error)

func (f stubTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newTestTrust(body string, status int) *TrustStore {
	t := defaultTrustConfig()
	t.MinStepIntervalMS = minPace
	store := &TrustStore{
		config: t,
		client: &http.Client{Transport: stubTransport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: status,
				Body:       io.NopCloser(strings.NewReader(body)),
				Header:     make(http.Header),
			}, nil
		})},
	}
	return store
}

func TestNormalizeDomain(t *testing.T) {
	cases := map[string]string{
		"Example.COM:443": "example.com",
		"  Foo.Org. ":     "foo.org",
		"[::1]:8080":      "::1",
	}
	for in, want := range cases {
		if got := normalizeDomain(in); got != want {
			t.Errorf("normalizeDomain(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckAccessRequiresGrant(t *testing.T) {
	s := newTestTrust("User-agent: *\nDisallow: /\n", 200)
	if d := s.CheckAccess("https://example.org/page"); d.Allowed {
		t.Fatal("未授权域名不应放行")
	}
	if _, err := s.SetGrant("example.org", "allow"); err != nil {
		t.Fatal(err)
	}
	d := s.CheckAccess("https://example.org/page")
	if d.Allowed {
		t.Fatal("robots.txt Disallow: / 应阻止访问")
	}
	if !strings.Contains(d.Reason, "robots.txt") {
		t.Fatalf("期望 robots 拒绝原因，得到 %q", d.Reason)
	}

	s2 := newTestTrust("", 404)
	_, _ = s2.SetGrant("example.org", "allow")
	if d := s2.CheckAccess("https://example.org/page"); !d.Allowed {
		t.Fatalf("robots.txt 404 且已授权应放行: %+v", d)
	}

	_, _ = s2.SetGrant("example.org", "deny")
	if d := s2.CheckAccess("https://example.org/page"); d.Allowed {
		t.Fatal("deny 应阻止访问")
	}
	if d := s2.CheckAccess("http://127.0.0.1:8080/test"); !d.Allowed {
		t.Fatal("本地地址应默认允许")
	}
}

func TestRobotsSpecificGroupAndAllowOverride(t *testing.T) {
	robots := `User-agent: *
Disallow: /private

User-agent: SightBrowse
Disallow: /
Allow: /public
`
	s := newTestTrust(robots, 200)
	u, _ := url.Parse("https://example.org/public/page")
	if ok, _, _ := s.robotsAllowed(u); !ok {
		t.Fatal("SightBrowse 专属 Allow 应生效")
	}
	u2, _ := url.Parse("https://example.org/private/doc")
	if ok, _, _ := s.robotsAllowed(u2); ok {
		t.Fatal("SightBrowse 专属 Disallow 应优先于 * 组")
	}
}

func TestRobotsOverHTTPServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			_, _ = w.Write([]byte("User-agent: *\nDisallow: /secret\n"))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	s := newTestTrust("", 200)
	s.client = srv.Client()
	u, _ := url.Parse(srv.URL + "/secret")
	if ok, _, _ := s.robotsAllowed(u); ok {
		t.Fatal("/secret 应被 robots 禁止")
	}
	u2, _ := url.Parse(srv.URL + "/open")
	if ok, _, _ := s.robotsAllowed(u2); !ok {
		t.Fatal("/open 应被 robots 允许")
	}
}

func TestDetectChallenge(t *testing.T) {
	if r := DetectChallenge("Just a moment...", "", 0); r == "" {
		t.Fatal("应识别 Cloudflare 挑战页")
	}
	if r := DetectChallenge("", "请完成验证码后继续", 0); r == "" {
		t.Fatal("应识别中文验证码")
	}
	if r := DetectChallenge("", "正常页面", 403); r == "" {
		t.Fatal("应识别 HTTP 403")
	}
	if r := DetectChallenge("商品搜索结果", "MacBook Air 13寸", 200); r != "" {
		t.Fatalf("正常页面被误判: %s", r)
	}
}

func TestUserAgentHonestIdentity(t *testing.T) {
	s := newTestTrust("", 404)
	ua := s.UserAgent("Mozilla/5.0 Chrome/143.0.0.0 Safari/537.36")
	if !strings.Contains(ua, trustProduct) {
		t.Fatalf("UA 缺少诚实标识: %s", ua)
	}
	if strings.Contains(s.UserAgent(s.UserAgent("Mozilla/5.0 Chrome/143")), trustProduct+trustProduct) {
		t.Fatal("重复追加标识")
	}
}

func TestWaitPaceMinimum(t *testing.T) {
	s := newTestTrust("", 404)
	start := time.Now()
	s.WaitPace()
	s.WaitPace()
	if elapsed := time.Since(start); elapsed < 180*time.Millisecond {
		t.Fatalf("节奏闸门未生效: %v", elapsed)
	}
}
