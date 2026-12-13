package proto

// SearchResult is one hit from a search over session titles and message
// text, as the server reports it.
type SearchResult struct {
	SessionID    string  `json:"session_id"`
	SessionTitle string  `json:"session_title"`
	MessageID    string  `json:"message_id,omitempty"`
	Role         string  `json:"role,omitempty"`
	Kind         string  `json:"kind"`
	Source       string  `json:"source"`
	Snippet      string  `json:"snippet"`
	Time         int64   `json:"time"`
	Rank         float64 `json:"rank"`
}
