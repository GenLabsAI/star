package proto

// SearchResult is one hit from a search over session titles and message
// parts, as the server reports it. The shape is the same one the terminal and
// Star Desktop read: one shared ranking, one shared row.
type SearchResult struct {
	SessionID    string `json:"session_id"`
	SessionTitle string `json:"session_title"`
	MessageID    string `json:"message_id,omitempty"`
	Role         string `json:"role,omitempty"`
	// Kind says what matched: a session title or a message part.
	Kind string `json:"kind"`
	// Part says where in the session the match is: title, message, answer,
	// command, output or reasoning. PartLabel is its human name, so every
	// client prints the same words.
	Part      string `json:"part,omitempty"`
	PartLabel string `json:"part_label,omitempty"`
	Source    string `json:"source"`
	// Project is the hit's project, when the search covered more than one.
	Project string `json:"project,omitempty"`
	// Snippet is one line around the match, with the matched words wrapped
	// in `{{` and `}}`.
	Snippet string `json:"snippet"`
	// Time is when the hit happened, in Unix seconds.
	Time int64 `json:"time"`
	// Rank is the relevance score: higher is better, and the list is in this
	// order.
	Rank float64 `json:"rank"`
}
