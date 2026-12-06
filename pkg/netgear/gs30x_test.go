package netgear

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

const (
	gs30xTestSID  = "gs308testsession"
	gs30xTestHash = "gs308testhash"
)

// gs30xSwitch is a fake GS308EPP serving pages captured from a real switch
// (with the security hash replaced) and recording every request.
type gs30xSwitch struct {
	t            *testing.T
	statusPage   string
	settingsPage string
	expiredPage  string
	postReply    string

	mu       sync.Mutex
	requests []recordedRequest
}

func newGS30xSwitch(t *testing.T) *gs30xSwitch {
	t.Helper()
	return &gs30xSwitch{
		t:            t,
		statusPage:   readFixture(t, "testdata/gs308epp/getPoePortStatus.cgi.html"),
		settingsPage: readFixture(t, "testdata/gs308epp/PoEPortConfig.cgi.html"),
		expiredPage:  readFixture(t, "testdata/gs308epp/sessionExpired.html"),
		postReply:    "SUCCESS",
	}
}

func (s *gs30xSwitch) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rawBody, err := io.ReadAll(r.Body)
	if err != nil {
		s.t.Errorf("read body: %v", err)
		return
	}
	form, err := url.ParseQuery(string(rawBody))
	if err != nil {
		s.t.Errorf("parse form: %v", err)
		return
	}
	s.mu.Lock()
	s.requests = append(s.requests, recordedRequest{method: r.Method, path: r.URL.Path, form: form, rawBody: string(rawBody)})
	s.mu.Unlock()

	// The firmware answers an unknown or expired session with a script
	// redirect to /login.cgi.
	if cookie, err := r.Cookie("SID"); err != nil || cookie.Value != gs30xTestSID {
		fmt.Fprint(w, s.expiredPage)
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/getPoePortStatus.cgi":
		fmt.Fprint(w, s.statusPage)
	case r.Method == http.MethodGet && r.URL.Path == "/PoEPortConfig.cgi":
		fmt.Fprint(w, s.settingsPage)
	case r.Method == http.MethodPost && r.URL.Path == "/PoEPortConfig.cgi":
		if form.Get("hash") != gs30xTestHash {
			fmt.Fprint(w, "FAIL")
			return
		}
		fmt.Fprint(w, s.postReply)
	default:
		http.NotFound(w, r)
	}
}

func (s *gs30xSwitch) posts() []recordedRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	var posts []recordedRequest
	for _, request := range s.requests {
		if request.method == http.MethodPost {
			posts = append(posts, request)
		}
	}
	return posts
}

func newGS30xClientWithToken(t *testing.T, fake *gs30xSwitch, token string) *Client {
	t.Helper()
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	address := strings.TrimPrefix(server.URL, "http://")
	tokens := NewMemoryTokenManager()
	if err := tokens.StoreToken(context.Background(), address, token, ModelGS308EPP); err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(address, WithTokenManager(tokens), WithEnvironmentAuth(false))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func newGS30xClient(t *testing.T, fake *gs30xSwitch) *Client {
	return newGS30xClientWithToken(t, fake, gs30xTestSID)
}

func TestGS30xStatusParsesRealPage(t *testing.T) {
	client := newGS30xClient(t, newGS30xSwitch(t))
	statuses, err := client.POE().GetStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 8 {
		t.Fatalf("got %d ports, want 8", len(statuses))
	}
	for index, status := range statuses {
		if status.PortID != index+1 {
			t.Fatalf("entry %d has port %d", index, status.PortID)
		}
	}
	// Port 3 had a BrightSign player drawing power when the page was captured.
	want := POEPortStatus{
		PortID:       3,
		Status:       "Delivering Power",
		PowerClass:   "4",
		VoltageV:     53,
		CurrentMA:    77,
		PowerW:       4.1,
		TemperatureC: 47,
		ErrorStatus:  "No Error",
	}
	if statuses[2] != want {
		t.Fatalf("port 3 = %+v, want %+v", statuses[2], want)
	}
	idle := statuses[1]
	if idle.Status != "Searching" || idle.PowerClass != "Unknown" || idle.PowerW != 0 || idle.TemperatureC != 47 {
		t.Fatalf("port 2 = %+v", idle)
	}
}

func TestGS30xStatusRejectsUnparseableNumber(t *testing.T) {
	fake := newGS30xSwitch(t)
	fake.statusPage = strings.Replace(fake.statusPage, "<span>4.1</span>", "<span>POWER_KEY</span>", 1)
	client := newGS30xClient(t, fake)
	_, err := client.POE().GetStatus(context.Background())
	if err == nil || !strings.Contains(err.Error(), "POWER_KEY") {
		t.Fatalf("got %v, want an error naming the bad value", err)
	}
}

func TestGS30xStatusRejectsPageWithoutPorts(t *testing.T) {
	fake := newGS30xSwitch(t)
	fake.statusPage = "<html><body>no ports here</body></html>"
	client := newGS30xClient(t, fake)
	_, err := client.POE().GetStatus(context.Background())
	var netgearError *Error
	if !errors.As(err, &netgearError) || netgearError.Type != ErrorTypeParsing {
		t.Fatalf("got %v, want a parsing error", err)
	}
}

func TestGS30xSettingsParsesRealPage(t *testing.T) {
	client := newGS30xClient(t, newGS30xSwitch(t))
	settings, err := client.POE().GetSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(settings) != 8 {
		t.Fatalf("got %d ports, want 8", len(settings))
	}
	want := POEPortSettings{
		PortID:              3,
		Enabled:             true,
		Mode:                POEMode8023at,
		Priority:            POEPriorityLow,
		PowerLimitType:      POELimitTypeUser,
		PowerLimitW:         30.0,
		DetectionType:       "IEEE 802",
		LongerDetectionTime: false,
	}
	if settings[2] != want {
		t.Fatalf("port 3 = %+v, want %+v", settings[2], want)
	}
}

func TestGS30xSettingsReadsDisabledPort(t *testing.T) {
	fake := newGS30xSwitch(t)
	marker := `<input type="hidden" class="port" value="3">`
	index := strings.Index(fake.settingsPage, marker)
	if index < 0 {
		t.Fatal("fixture has no port 3")
	}
	// hidPortPwr comes before the port number inside each list item.
	itemStart := strings.LastIndex(fake.settingsPage[:index], "poePortSettingListItem")
	item := strings.Replace(fake.settingsPage[itemStart:index],
		`id="hidPortPwr" value="1"`, `id="hidPortPwr" value="0"`, 1)
	fake.settingsPage = fake.settingsPage[:itemStart] + item + fake.settingsPage[index:]
	client := newGS30xClient(t, fake)
	setting, err := client.POE().GetPortSettings(context.Background(), 3)
	if err != nil {
		t.Fatal(err)
	}
	if setting.Enabled {
		t.Fatal("port 3 reported enabled")
	}
}

func TestGS30xDisablePortPostsCurrentSettingsBack(t *testing.T) {
	fake := newGS30xSwitch(t)
	client := newGS30xClient(t, fake)
	if err := client.POE().DisablePort(context.Background(), 3); err != nil {
		t.Fatal(err)
	}
	posts := fake.posts()
	if len(posts) != 1 {
		t.Fatalf("got %d POSTs, want 1", len(posts))
	}
	want := url.Values{
		"hash":           {gs30xTestHash},
		"ACTION":         {"Apply"},
		"portID":         {"2"},
		"ADMIN_MODE":     {"0"},
		"PORT_PRIO":      {"0"},
		"POW_MOD":        {"3"},
		"POW_LIMT_TYP":   {"2"},
		"POW_LIMT":       {"30.0"},
		"DETEC_TYP":      {"2"},
		"DISCONNECT_TYP": {"2"},
	}
	if got := posts[0].form.Encode(); got != want.Encode() {
		t.Fatalf("form\n got %s\nwant %s", got, want.Encode())
	}
	if posts[0].path != "/PoEPortConfig.cgi" {
		t.Fatalf("posted to %s", posts[0].path)
	}
}

func TestGS30xEnablePortSendsAdminModeOne(t *testing.T) {
	fake := newGS30xSwitch(t)
	client := newGS30xClient(t, fake)
	if err := client.POE().EnablePort(context.Background(), 4); err != nil {
		t.Fatal(err)
	}
	form := fake.posts()[0].form
	if form.Get("ADMIN_MODE") != "1" || form.Get("portID") != "3" {
		t.Fatalf("form = %v", form)
	}
}

func TestGS30xUpdateRejectsFailureReply(t *testing.T) {
	fake := newGS30xSwitch(t)
	fake.postReply = "FAIL"
	client := newGS30xClient(t, fake)
	err := client.POE().DisablePort(context.Background(), 3)
	if err == nil || !strings.Contains(err.Error(), "FAIL") {
		t.Fatalf("got %v, want the switch's reply in the error", err)
	}
}

func TestGS30xUpdateRejectsUnsupportedFields(t *testing.T) {
	fake := newGS30xSwitch(t)
	client := newGS30xClient(t, fake)
	priority := POEPriorityHigh
	err := client.POE().UpdatePort(context.Background(), POEPortUpdate{PortID: 3, Priority: &priority})
	if err == nil {
		t.Fatal("update with an unsupported field succeeded")
	}
	if len(fake.posts()) != 0 {
		t.Fatal("unsupported update reached the switch")
	}
}

func TestGS30xUpdateRejectsPortOutOfRange(t *testing.T) {
	for _, port := range []int{0, 9} {
		fake := newGS30xSwitch(t)
		client := newGS30xClient(t, fake)
		if err := client.POE().DisablePort(context.Background(), port); err == nil {
			t.Fatalf("port %d accepted", port)
		}
		if len(fake.posts()) != 0 {
			t.Fatalf("port %d reached the switch", port)
		}
	}
}

func TestGS30xCyclePowerSendsReset(t *testing.T) {
	fake := newGS30xSwitch(t)
	client := newGS30xClient(t, fake)
	if err := client.POE().CyclePower(context.Background(), 3, 4); err != nil {
		t.Fatal(err)
	}
	posts := fake.posts()
	if len(posts) != 1 {
		t.Fatalf("got %d POSTs, want 1", len(posts))
	}
	want := url.Values{"hash": {gs30xTestHash}, "ACTION": {"Reset"}, "port2": {"checked"}, "port3": {"checked"}}
	if got := posts[0].form.Encode(); got != want.Encode() {
		t.Fatalf("form\n got %s\nwant %s", got, want.Encode())
	}
}

func TestGS30xCyclePowerRejectsPortOutOfRange(t *testing.T) {
	fake := newGS30xSwitch(t)
	client := newGS30xClient(t, fake)
	if err := client.POE().CyclePower(context.Background(), 9); err == nil {
		t.Fatal("port 9 accepted")
	}
	if len(fake.posts()) != 0 {
		t.Fatal("rejected cycle reached the switch")
	}
}

func TestGS30xExpiredSessionReturnsSessionExpired(t *testing.T) {
	client := newGS30xClientWithToken(t, newGS30xSwitch(t), "expired")
	_, err := client.POE().GetStatus(context.Background())
	if !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("got %v, want ErrSessionExpired", err)
	}
	if client.IsAuthenticated() {
		t.Fatal("expired token not cleared")
	}
}
