package cloud

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHubAskQuestionAndPendingNull(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/deca/v1/threads/ask/question", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"thread_id":"ask","run_id":"r9","state":"waiting","answered":false,"pending_question":{"id":"q-ask","method":"ask","input_kind":"choice","text":"Approve hub chat proof?","options":[{"id":"yes","label":"yes","kind":"","description":""},{"id":"no","label":"no","kind":"","description":""}]},"question":{"id":"q-ask","method":"ask","text":"Approve hub chat proof?"}}`))
	})
	mux.HandleFunc("/deca/v1/threads/answered/question", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"thread_id":"answered","run_id":"r9","state":"stopped","answered":true,"pending_question":null,"question":{"id":"q-old","method":"ask","text":"Already answered","answered":true,"answer":"yes"}}`))
	})
	mux.HandleFunc("/deca/v1/runs/r9/answer", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer owner" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"not your thread"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewClient(srv.URL, "owner", "")
	info, err := c.HubGetQuestion(context.Background(), "ask")
	require.NoError(t, err)
	raw := info.Pending()
	require.NotNil(t, raw)
	q := ParseHubQuestion(raw)
	require.NotNil(t, q)
	require.Equal(t, "q-ask", q.ID)
	require.Equal(t, "ask", q.Method)
	require.Equal(t, "Approve hub chat proof?", q.Prompt)
	require.Len(t, q.Options, 2)
	body := q.AnswerPayload("yes", "", "select")
	require.Equal(t, "yes", body["option_id"])
	require.Equal(t, "yes", body["answer"])
	require.Equal(t, "select", body["action"])
	require.Equal(t, "q-ask", body["question_id"])

	info, err = c.HubGetQuestion(context.Background(), "answered")
	require.NoError(t, err)
	require.Nil(t, info.Pending(), "a null pending_question must not fall back to the last answered question")

	_, err = c.HubAnswer(context.Background(), "ask", "r9", body)
	require.NoError(t, err)
	wrong := NewClient(srv.URL, "someone-else", "")
	_, err = wrong.HubAnswer(context.Background(), "ask", "r9", body)
	require.Error(t, err)
	require.ErrorContains(t, err, "HTTP 403")
	require.ErrorContains(t, err, "cannot act")
}
