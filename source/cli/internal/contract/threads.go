package contract

// ThreadOps is everything one run changes about a pull request's threads.
//
// It is lydite's own shape and a private wire: it is written to the path
// --ops names rather than into .lydite-reports/, because nothing about it is
// promised to a consumer and a command that reaches no verdict writes no
// report document — `lydite test plan` is the precedent.
type ThreadOps struct {
	Version     int            `json:"version"`
	PullRequest int            `json:"pull_request"`
	Head        string         `json:"head"`
	Create      []ThreadCreate `json:"create,omitempty"`
	Reply       []ThreadReply  `json:"reply,omitempty"`
	Delete      []ThreadDelete `json:"delete,omitempty"`
}

// ThreadCreate opens a thread on a line, or on a file.
type ThreadCreate struct {
	Fingerprint string `json:"fingerprint"`
	Path        string `json:"path"`
	// Line is the line to anchor to, and is zero when Subject is "file".
	Line int `json:"line,omitempty"`
	// Subject is "line" or "file", which is how far the claim reaches into
	// the change. A hosting platform that anchors to a diff cannot put a
	// comment on a line the change did not touch, and pointing at a nearby
	// one it did would be the surface lying about where the problem is.
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

// ThreadReply adds to a thread that is being left standing.
type ThreadReply struct {
	Comment int64  `json:"comment"`
	Body    string `json:"body"`
}

// ThreadDelete removes one comment lydite wrote.
//
// Refused is what to say instead when the platform will not delete it. An
// identity may only delete comments it authored, so a repository that
// installed the app after lydite had already written threads under its own
// `github-actions[bot]` has threads neither identity can clear — the handover
// corner case ADR 0031 states rather than engineers around. The body travels
// with the operation rather than being composed by whatever applies it,
// because a transport that writes its own prose is a second place lydite's
// words live.
type ThreadDelete struct {
	Comment int64  `json:"comment"`
	Refused string `json:"refused"`
}
