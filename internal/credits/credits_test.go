package credits

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// withStub points the package client at a stub server for one test.
func withStub(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	previous := HTTPClient
	HTTPClient = server.Client()
	t.Cleanup(func() {
		HTTPClient = previous
		server.Close()
	})
	return server
}

func TestFetchUsesBearerKeyAndReadsTheLedger(t *testing.T) {
	t.Parallel()
	var gotAuth, gotBody string
	server := withStub(t, func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/get_user_credits", r.URL.Path)
		gotAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		_, _ = w.Write([]byte(`{"credits":4750}`))
	})

	left, err := Fetch(context.Background(), server.URL, "user-key", "session-1")
	require.NoError(t, err)
	require.Equal(t, 4750.0, left)
	require.Equal(t, "Bearer user-key", gotAuth)
	require.Equal(t, "{}", gotBody, "a key is sent as a Bearer token, never in the body")
}

func TestFetchSendsSessionInBodyWithoutAKey(t *testing.T) {
	t.Parallel()
	var gotAuth string
	var body map[string]string
	server := withStub(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		require.NoError(t, json.Unmarshal(raw, &body))
		_, _ = w.Write([]byte(`{"credits":12.5}`))
	})

	left, err := Fetch(context.Background(), server.URL, "", "session-1")
	require.NoError(t, err)
	require.Equal(t, 12.5, left)
	require.Empty(t, gotAuth)
	require.Equal(t, "session-1", body["session_id"])
}

func TestFetchReportsRefusedCredentials(t *testing.T) {
	t.Parallel()
	server := withStub(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"Not authenticated"}`))
	})

	_, err := Fetch(context.Background(), server.URL, "bad-key", "")
	require.ErrorIs(t, err, ErrNoCredential)
	require.Equal(t, "not signed in", Reason(err))
}

func TestFetchRefusesAResponseWithoutABalance(t *testing.T) {
	t.Parallel()
	server := withStub(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	_, err := Fetch(context.Background(), server.URL, "key", "")
	require.Error(t, err)
	require.Equal(t, "server sent no balance", Reason(err))
}

func TestFetchTreatsAnImpossibleBalanceAsUnknown(t *testing.T) {
	t.Parallel()
	server := withStub(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"credits":-4}`))
	})

	_, err := Fetch(context.Background(), server.URL, "key", "")
	require.Error(t, err)
}

func TestFetchWithoutCredentialsNeverAsks(t *testing.T) {
	t.Parallel()
	called := false
	server := withStub(t, func(w http.ResponseWriter, _ *http.Request) {
		called = true
	})

	_, err := Fetch(context.Background(), server.URL, "", "")
	require.ErrorIs(t, err, ErrNoCredential)
	require.False(t, called)
}

func TestFetchReportsADownServerInOneLine(t *testing.T) {
	t.Parallel()
	server := withStub(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})

	_, err := Fetch(context.Background(), server.URL, "key", "")
	require.Error(t, err)
	require.Equal(t, "server did not answer", Reason(err))
}

func TestFormatKeepsEveryDigit(t *testing.T) {
	t.Parallel()
	cases := map[float64]string{
		0:        "0",
		12.5:     "12.5",
		1000:     "1,000",
		4750:     "4,750",
		4884.845: "4,884.845",
		1234567:  "1,234,567",
	}
	for value, want := range cases {
		require.Equal(t, want, Format(value), "Format(%v)", value)
	}
}

func TestTrackerMeasuresARunFromTheLedger(t *testing.T) {
	t.Parallel()
	var tracker Tracker
	tracker.Observe(4750)
	tracker.StartRun()
	tracker.Observe(4740)
	spent, ok := tracker.Spent()
	require.True(t, ok)
	require.Equal(t, 10.0, spent)

	tracker.Observe(4712.5)
	tracker.EndRun()
	last, ok := tracker.LastRun()
	require.True(t, ok)
	require.Equal(t, 37.5, last)
	require.False(t, tracker.Running())
}

func TestTrackerDoesNotCallAnUnchargedRunFree(t *testing.T) {
	t.Parallel()
	var tracker Tracker
	tracker.Observe(4750)
	tracker.StartRun()
	tracker.Observe(4750) // the charge has not landed yet
	_, ok := tracker.Spent()
	require.False(t, ok, "an uncharged run has no measurable cost, and zero would say it was free")
	require.False(t, tracker.EndRun())
	_, ok = tracker.LastRun()
	require.False(t, ok)

	// The follow-up read finds the charge; the run's cost is then known.
	anchor, ok := tracker.Anchor()
	require.True(t, ok)
	tracker.Observe(4749.2)
	tracker.SetLastRun(anchor - 4749.2)
	last, ok := tracker.LastRun()
	require.True(t, ok)
	require.InDelta(t, 0.8, last, 1e-9)
}

func TestTrackerLeavesARunUnknownWhenTheBalanceRises(t *testing.T) {
	t.Parallel()
	var tracker Tracker
	tracker.Observe(100)
	tracker.StartRun()
	tracker.Observe(5100) // a top-up landed mid-run
	_, ok := tracker.Spent()
	require.False(t, ok)
	tracker.EndRun()
	_, ok = tracker.LastRun()
	require.False(t, ok, "a top-up mid-run means the run's cost cannot be isolated")
}

func TestTrackerDropsTheNumberWhenAReadFails(t *testing.T) {
	t.Parallel()
	var tracker Tracker
	tracker.Observe(4750)
	_, known := tracker.Left()
	require.True(t, known)

	tracker.Fail("server did not answer")
	_, ok := tracker.Left()
	require.False(t, ok, "a stale balance is a wrong balance")
	require.Equal(t, "server did not answer", tracker.Reason())
}

func TestTrackerSaysLowOnceAndRearms(t *testing.T) {
	t.Parallel()
	var tracker Tracker
	tracker.Observe(1500)
	require.False(t, tracker.TakeLowNotice())

	tracker.Observe(900)
	require.True(t, tracker.TakeLowNotice())
	require.False(t, tracker.TakeLowNotice(), "the notice is said once")

	tracker.Observe(400)
	require.False(t, tracker.TakeLowNotice())

	tracker.Observe(2000)
	require.False(t, tracker.TakeLowNotice())
	tracker.Observe(700)
	require.True(t, tracker.TakeLowNotice(), "a new crossing is news again")
}

func TestReasonIsShortForEveryError(t *testing.T) {
	t.Parallel()
	for _, err := range []error{
		ErrNoCredential,
		context.DeadlineExceeded,
		errors.New("The account server answered HTTP 503"),
		errors.New("The account server sent no balance"),
	} {
		reason := Reason(err)
		require.NotEmpty(t, reason)
		require.LessOrEqual(t, len(reason), 40, "one short line: %q", reason)
	}
}
