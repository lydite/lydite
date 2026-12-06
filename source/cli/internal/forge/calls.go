package forge

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"lydite/lydite/internal/clearance"
	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/threads"
)

// HeadSHA resolves a pull request's current head.
//
// A comment event names an issue, never a revision, so this is the step that
// turns "someone commented on pull request 40" into the commit a decision
// can be about. Resolving it explicitly rather than trusting anything in the
// comment is the whole reason a clearance can name a revision at all.
func (c *Client) HeadSHA(ctx context.Context, repo Repo, number int) (string, error) {
	var pr struct {
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	path := fmt.Sprintf("/repos/%s/%s/pulls/%d", escape(repo.Owner), escape(repo.Name), number)
	if err := c.do(ctx, "GET", path, nil, &pr); err != nil {
		return "", fmt.Errorf("resolving the head of %s#%d: %w", repo, number, err)
	}
	if pr.Head.SHA == "" {
		return "", fmt.Errorf("%s#%d reports no head revision", repo, number)
	}
	return pr.Head.SHA, nil
}

// PullRequestTitle resolves a pull request's current title.
//
// A comment event names an issue, and an issue_comment payload's own title —
// event.Issue.Title — is the comment thread's, which is the pull request's
// title only by convention and never guaranteed to still be. Squash merge
// lands the title as the commit that ships, so a declaration read from a
// stale copy could pass a break the title no longer carries, or miss one a
// later edit added — resolved live, the way the head itself is.
func (c *Client) PullRequestTitle(ctx context.Context, repo Repo, number int) (string, error) {
	var pr struct {
		Title string `json:"title"`
	}
	path := fmt.Sprintf("/repos/%s/%s/pulls/%d", escape(repo.Owner), escape(repo.Name), number)
	if err := c.do(ctx, "GET", path, nil, &pr); err != nil {
		return "", fmt.Errorf("resolving the title of %s#%d: %w", repo, number, err)
	}
	return pr.Title, nil
}

// CanWrite reports whether a user may push to the repository.
//
// This is read about the commenter rather than taken from the comment, which
// is what makes it usable as a floor: nothing an author writes can produce
// it. It is not the whole of the trust — whoever holds the repository's
// credentials satisfies it — and that residual gap stands: an authenticator
// code cannot close it (ADR 0052), because it cannot bind itself to the
// revision it clears.
func (c *Client) CanWrite(ctx context.Context, repo Repo, user string) (bool, error) {
	var perm struct {
		Permission string `json:"permission"`
	}
	path := fmt.Sprintf("/repos/%s/%s/collaborators/%s/permission",
		escape(repo.Owner), escape(repo.Name), escape(user))
	if err := c.do(ctx, "GET", path, nil, &perm); err != nil {
		// A user who is not a collaborator at all answers 404, which is
		// the commonest case on a public repository and is an answer
		// rather than a failure.
		if NotFound(err) {
			return false, nil
		}
		return false, fmt.Errorf("reading %s's permission on %s: %w", user, repo, err)
	}
	return perm.Permission == "admin" || perm.Permission == "write" || perm.Permission == "maintain", nil
}

// ReferralStatus returns the referral status standing on a revision, or nil
// when none is.
//
// The platform returns statuses newest first, so the first match under the
// context is the standing one. Older entries under the same context are the
// history of that revision's verdict and are deliberately not merged into
// the answer: what is in force is one state, and reading further back would
// find a pending entry underneath every clearance.
func (c *Client) ReferralStatus(ctx context.Context, repo Repo, sha string) (*clearance.Status, error) {
	var statuses []struct {
		State       string    `json:"state"`
		Context     string    `json:"context"`
		Description string    `json:"description"`
		CreatedAt   time.Time `json:"created_at"`
	}
	path := fmt.Sprintf("/repos/%s/%s/commits/%s/statuses?per_page=100",
		escape(repo.Owner), escape(repo.Name), escape(sha))
	if err := c.do(ctx, "GET", path, nil, &statuses); err != nil {
		if NotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading the statuses on %s: %w", short(sha), err)
	}
	for _, s := range statuses {
		if s.Context != clearance.Context {
			continue
		}
		return &clearance.Status{
			State:       clearance.State(s.State),
			Description: s.Description,
			CreatedAt:   s.CreatedAt,
		}, nil
	}
	return nil, nil
}

// PostStatus records one status document on the revision it names.
//
// The document is what a caller decided; this writes it and reads nothing back
// into the decision. The pull request it also names places the verdict for a
// step that posts under the App's identity, and is not part of a commit status
// the REST API takes — a status belongs to a revision.
//
// The description is what a reader sees beside a yellow dot that otherwise
// looks like a job still running, so it names what is being waited for
// rather than restating the state.
func (c *Client) PostStatus(ctx context.Context, repo Repo, s Status) error {
	s = s.clipped()
	body := map[string]string{
		"state":       string(s.State),
		"context":     s.Context,
		"description": s.Description,
	}
	if s.TargetURL != "" {
		body["target_url"] = s.TargetURL
	}
	path := fmt.Sprintf("/repos/%s/%s/statuses/%s", escape(repo.Owner), escape(repo.Name), escape(s.SHA))
	if err := c.do(ctx, "POST", path, body, nil); err != nil {
		return fmt.Errorf("publishing %s on %s: %w", s.State, short(s.SHA), err)
	}
	return nil
}

// ChangedPaths lists the file names a pull request touches.
//
// This is metadata the platform holds about the pull request, and not its
// contents: nothing here is compiled, and nothing beyond the strings
// themselves is parsed. That is what lets the comment surface ask for it at
// all — `/lydite exempt` derives a proposal's paths from what the platform
// reports changed, never from what a commenter says changed, and never from a
// tree the clearance job (which holds a writing token) would have to
// materialise. `clear` and `explain` ask the platform nothing about the pull
// request itself.
//
// A rename contributes both of its names. Counting only the destination would
// let a file move into or out of an exempt tree with the proposal none the
// wiser.
//
// The walk is capped, and reaching the cap is an error rather than a shorter
// answer: a proposal derived from part of a change names fewer paths than the
// change needs covered, which is the one way this verb could produce an entry
// narrower than the reader believes.
func (c *Client) ChangedPaths(ctx context.Context, repo Repo, number int) ([]string, error) {
	var out []string
	for page := range filesPages {
		var files []struct {
			Filename string `json:"filename"`
			Previous string `json:"previous_filename"`
		}
		path := fmt.Sprintf("/repos/%s/%s/pulls/%d/files?per_page=%d&page=%d",
			escape(repo.Owner), escape(repo.Name), number, filesPerPage, page+1)
		if err := c.do(ctx, "GET", path, nil, &files); err != nil {
			return nil, fmt.Errorf("reading the changed paths of %s#%d: %w", repo, number, err)
		}
		for _, f := range files {
			out = append(out, f.Filename)
			if f.Previous != "" {
				out = append(out, f.Previous)
			}
		}
		if len(files) < filesPerPage {
			return out, nil
		}
	}
	return nil, fmt.Errorf("%s#%d changes more than %d files, which is more than lydite lists: "+
		"a proposal derived from part of a change covers less than the change does",
		repo, number, filesPages*filesPerPage)
}

// filesPages and filesPerPage bound the walk, the same shape reviewPages and
// reviewPerPage take: a `range` and a page size, so there is no boundary to
// shift and no step to drop.
const (
	filesPages   = 30
	filesPerPage = 100
)

// Comment is one comment on a pull request's conversation.
type Comment struct {
	ID   int64  `json:"id"`
	Body string `json:"body"`
	User struct {
		Login string `json:"login"`
	} `json:"user"`
}

// IssueComment is one comment on an issue's or a pull request's
// conversation, as the platform holds it now.
type IssueComment struct {
	Body      string
	Author    string
	CreatedAt time.Time
	// Number is the issue or pull request the comment is on. The two share
	// one numbering, and OnPullRequest says which this is.
	Number        int
	OnPullRequest bool
}

// IssueComment resolves one conversation comment by its id, and whether the
// thread it is on is a pull request.
//
// A webhook payload carries a copy of all of this, and that copy is only what
// the comment said when the event was delivered: a comment edited since then
// reads differently here, and one deleted since then is a 404 rather than a
// command. Everything a decision is made from is read live, so the payload
// only ever contributes the id.
//
// That makes two requests. The comment names its thread only as an issue URL,
// which is the same for an issue and a pull request, and the issue is the one
// document that tells the two apart. A comment with no author — a deleted
// account — or no readable thread is refused rather than answered: a
// permission is read about the author, and a decision is about a pull request.
func (c *Client) IssueComment(ctx context.Context, repo Repo, id int64) (IssueComment, error) {
	var comment struct {
		Body      string    `json:"body"`
		CreatedAt time.Time `json:"created_at"`
		IssueURL  string    `json:"issue_url"`
		User      *struct {
			Login string `json:"login"`
		} `json:"user"`
	}
	path := fmt.Sprintf("/repos/%s/%s/issues/comments/%d", escape(repo.Owner), escape(repo.Name), id)
	if err := c.do(ctx, "GET", path, nil, &comment); err != nil {
		return IssueComment{}, fmt.Errorf("reading comment %d on %s: %w", id, repo, err)
	}
	if comment.User == nil || comment.User.Login == "" {
		return IssueComment{}, fmt.Errorf("comment %d on %s reports no author", id, repo)
	}
	number, err := issueNumber(comment.IssueURL)
	if err != nil {
		return IssueComment{}, fmt.Errorf("comment %d on %s: %w", id, repo, err)
	}

	var issue struct {
		// PullRequest is present only on an issue that is a pull request.
		PullRequest *struct {
			URL string `json:"url"`
		} `json:"pull_request"`
	}
	path = fmt.Sprintf("/repos/%s/%s/issues/%d", escape(repo.Owner), escape(repo.Name), number)
	if err := c.do(ctx, "GET", path, nil, &issue); err != nil {
		return IssueComment{}, fmt.Errorf("reading %s#%d, which comment %d is on: %w", repo, number, id, err)
	}
	return IssueComment{
		Body:          comment.Body,
		Author:        comment.User.Login,
		CreatedAt:     comment.CreatedAt,
		Number:        number,
		OnPullRequest: issue.PullRequest != nil,
	}, nil
}

// issueNumber reads the number an issue URL ends in. The last `/issues/` is
// the one read, since an owner or a repository may itself be named `issues`.
func issueNumber(issueURL string) (int, error) {
	i := strings.LastIndex(issueURL, "/issues/")
	if i < 0 {
		return 0, fmt.Errorf("the issue URL %q names no issue", issueURL)
	}
	number, err := strconv.Atoi(issueURL[i+len("/issues/"):])
	if err != nil || number <= 0 {
		return 0, fmt.Errorf("the issue URL %q names no issue number", issueURL)
	}
	return number, nil
}

// FindComment returns the first comment opening with marker, or nil.
//
// The marker is an HTML comment in the body rather than a match on the
// author, because the author is whoever's token the workflow runs under and
// that is not lydite's to rely on. Matching on our own text also means a
// person editing the comment's prose below it does not detach it.
//
// It has to be the first thing in the body, and that is the whole of what
// keeps this from writing over somebody. The platform's quote-reply copies
// the raw markdown of the comment it answers, HTML comment included, so a
// marker matched anywhere would make a person quoting lydite's verdict the
// author of the comment the next run replaces wholesale — with a token
// holding `pull-requests: write`. Every comment lydite renders opens with it
// (ui.Comment.Render writes it first), so nothing of lydite's is lost by
// asking.
//
// The same rule is in the relay's findComment and in the `github-token`
// fallback's jq. One upsert with three implementations is what ADR 0022's two
// identities cost, and they have to agree.
func (c *Client) FindComment(ctx context.Context, repo Repo, number int, marker string) (*Comment, error) {
	// A busy pull request holds more comments than one page, and the
	// sticky one is the oldest lydite wrote — so the walk has to reach the
	// end rather than stopping at the first page.
	for page := 1; page <= 10; page++ {
		var comments []Comment
		path := fmt.Sprintf("/repos/%s/%s/issues/%d/comments?per_page=100&page=%d",
			escape(repo.Owner), escape(repo.Name), number, page)
		if err := c.do(ctx, "GET", path, nil, &comments); err != nil {
			return nil, fmt.Errorf("reading comments on %s#%d: %w", repo, number, err)
		}
		for _, comment := range comments {
			if strings.HasPrefix(comment.Body, marker) {
				return &comment, nil
			}
		}
		if len(comments) < 100 {
			break
		}
	}
	return nil, nil
}

// CreateComment adds a comment to a pull request's conversation.
func (c *Client) CreateComment(ctx context.Context, repo Repo, number int, body string) error {
	path := fmt.Sprintf("/repos/%s/%s/issues/%d/comments", escape(repo.Owner), escape(repo.Name), number)
	if err := c.do(ctx, "POST", path, map[string]string{"body": body}, nil); err != nil {
		return fmt.Errorf("commenting on %s#%d: %w", repo, number, err)
	}
	return nil
}

// UpdateComment replaces a comment's body.
func (c *Client) UpdateComment(ctx context.Context, repo Repo, id int64, body string) error {
	path := fmt.Sprintf("/repos/%s/%s/issues/comments/%d", escape(repo.Owner), escape(repo.Name), id)
	if err := c.do(ctx, "PATCH", path, map[string]string{"body": body}, nil); err != nil {
		return fmt.Errorf("updating comment %d on %s: %w", id, repo, err)
	}
	return nil
}

// UpsertComment keeps exactly one comment carrying marker on a pull request.
//
// One comment edited in place rather than one per push: a bot that appends a
// verdict to every push buries the conversation it is meant to inform, and
// the standing verdict is the only one that is true.
func (c *Client) UpsertComment(ctx context.Context, repo Repo, number int, marker, body string) error {
	existing, err := c.FindComment(ctx, repo, number, marker)
	if err != nil {
		return err
	}
	if existing == nil {
		return c.CreateComment(ctx, repo, number, body)
	}
	return c.UpdateComment(ctx, repo, existing.ID, body)
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// truncate keeps a description inside the platform's limit, which counts
// characters rather than bytes.
//
// A description cut off mid-word still says which verdict is in force, which
// is the part that matters; being rejected for length says nothing at all.
// Cutting on a rune boundary matters because a path or a rule name can carry
// anything the source does, and half a rune renders as a replacement
// character in the one line a reader gets.
func truncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max-1]) + "…"
}

// ReviewComment is one comment on a pull request's diff, as the platform
// reports it.
//
// Position and Line are two different questions and both are asked. Line is
// where the comment sits in the current diff; position comes back null when
// the change has moved out from under the comment, which is the only way to
// learn that the platform has collapsed a thread behind its "show outdated"
// toggle — a thread that blocks a merge and that the author cannot see.
//
// SubjectType is what keeps that reading honest. A comment on a whole file has
// no position by construction rather than by the change having moved, so the
// null alone would report every file-level thread as outdated and take it down
// and repost it on every push.
type reviewComment struct {
	ID          int64  `json:"id"`
	Body        string `json:"body"`
	Path        string `json:"path"`
	Line        *int   `json:"line"`
	Position    *int   `json:"position"`
	SubjectType string `json:"subject_type"`
	InReplyTo   int64  `json:"in_reply_to_id"`
}

// ReviewComments lists every comment on a pull request's diff, replies
// included.
//
// One listing rather than a query per finding: the delta needs the whole set
// to decide what has no thread yet, and asking per fingerprint would be one
// request per claim to learn the same thing.
//
// The walk is capped, and reaching the cap is an error rather than a shorter
// answer. A truncated listing is not safely partial: comments come back in
// creation order, so a thread whose root is inside the window and whose
// replies are past it arrives with only lydite's own comments in it — and
// the sole-participant rule would then delete a reviewer's words along with
// it. Refusing says so instead of guessing, which is what a pull request with
// more review comments than this deserves.
func (c *Client) ReviewComments(ctx context.Context, repo Repo, number int) ([]threads.Comment, error) {
	var out []threads.Comment
	for page := range reviewPages {
		var comments []reviewComment
		path := fmt.Sprintf("/repos/%s/%s/pulls/%d/comments?per_page=%d&page=%d",
			escape(repo.Owner), escape(repo.Name), number, reviewPerPage, page+1)
		if err := c.do(ctx, "GET", path, nil, &comments); err != nil {
			return nil, fmt.Errorf("reading the review comments on %s#%d: %w", repo, number, err)
		}
		for _, rc := range comments {
			out = append(out, threads.Comment{
				ID: rc.ID, Body: rc.Body, Path: rc.Path,
				Line:      derefOr(rc.Line, 0),
				Outdated:  rc.Position == nil && rc.SubjectType != "file",
				InReplyTo: rc.InReplyTo,
			})
		}
		if len(comments) < reviewPerPage {
			return out, nil
		}
	}
	return nil, fmt.Errorf("%s#%d has more than %d review comments, which is more than lydite reads: "+
		"a thread it cannot see whole is one it could take a reviewer's words down with",
		repo, number, reviewPages*reviewPerPage)
}

// reviewPages and reviewPerPage bound the walk. They are a `range` and a page
// size rather than a loop condition and an increment, so there is no boundary
// to shift and no step to drop: the walk visits exactly this many pages or
// stops at the first short one.
const (
	reviewPages   = 10
	reviewPerPage = 100
)

// CreateReview opens every line-anchored thread in one review.
//
// One review and not one comment each, because a review notifies once however
// many lines it touches, and a run that opens twelve threads individually
// sends twelve emails about one push. The event is COMMENT and never
// REQUEST_CHANGES or APPROVE: review approval is a different mechanism with
// different rules about who may give one, and lydite must not touch it.
//
// The review carries no body of its own. A summary line above the threads
// would be a second standing verdict beside the comment that already carries
// one, reposted on every push.
//
// A comment must anchor inside the diff's own hunks — the API answers 422 for
// a line outside them, where the web UI would have let a human comment. That
// is why a finding's anchor is decided by the gate that made it, against the
// changed-line map: those lines are a strict subset of what the platform
// accepts, so "lydite says anchorable" implies "the platform takes it" and
// never the reverse.
//
// **A file-anchored claim cannot travel here.** A review's comments are
// `DraftPullRequestReviewComment`, which has no `subjectType` field and
// requires a position — the API answers 422 for both. So CreateFileComment
// opens those one at a time, and a run is one review plus a call per thread
// that is about a file rather than a line.
func (c *Client) CreateReview(ctx context.Context, repo Repo, number int, head string, comments []contract.ThreadCreate) error {
	type reviewInput struct {
		Path string `json:"path"`
		Body string `json:"body"`
		Line int    `json:"line"`
	}
	inputs := make([]reviewInput, 0, len(comments))
	for _, create := range comments {
		if create.Subject == "file" {
			continue
		}
		inputs = append(inputs, reviewInput{Path: create.Path, Body: create.Body, Line: create.Line})
	}
	if len(inputs) == 0 {
		return nil
	}
	body := map[string]any{"event": "COMMENT", "comments": inputs}
	if head != "" {
		body["commit_id"] = head
	}
	path := fmt.Sprintf("/repos/%s/%s/pulls/%d/reviews", escape(repo.Owner), escape(repo.Name), number)
	if err := c.do(ctx, "POST", path, body, nil); err != nil {
		return fmt.Errorf("opening %d thread(s) on %s#%d: %w", len(inputs), repo, number, err)
	}
	return nil
}

// CreateFileComment opens a thread on a whole file.
//
// `subject_type: file` is accepted here and refused inside a review, which is
// why this exists separately. It needs the revision explicitly: a comment with
// no line has nothing else that places it.
func (c *Client) CreateFileComment(ctx context.Context, repo Repo, number int, head string, create contract.ThreadCreate) error {
	body := map[string]any{"path": create.Path, "body": create.Body, "subject_type": "file"}
	if head != "" {
		body["commit_id"] = head
	}
	path := fmt.Sprintf("/repos/%s/%s/pulls/%d/comments", escape(repo.Owner), escape(repo.Name), number)
	if err := c.do(ctx, "POST", path, body, nil); err != nil {
		return fmt.Errorf("opening a thread on %s in %s#%d: %w", create.Path, repo, number, err)
	}
	return nil
}

// ReplyToReviewComment adds to a thread rather than opening one.
//
// It is outside the review, because a review's comments[] can only open
// threads. A run is therefore one review plus a call per thread it leaves
// standing.
func (c *Client) ReplyToReviewComment(ctx context.Context, repo Repo, number int, id int64, body string) error {
	path := fmt.Sprintf("/repos/%s/%s/pulls/%d/comments/%d/replies",
		escape(repo.Owner), escape(repo.Name), number, id)
	if err := c.do(ctx, "POST", path, map[string]string{"body": body}, nil); err != nil {
		return fmt.Errorf("replying to review comment %d on %s#%d: %w", id, repo, number, err)
	}
	return nil
}

// DeleteReviewComment removes one comment lydite wrote.
//
// An identity may only delete what it authored, so this is refused for a
// thread the other identity opened — the handover between lydite's app and a
// consumer's own bot. The refusal is a 403 where the identity can see the
// comment and a 404 where it cannot, which is why the caller treats both the
// same way: answer it by replying, and read a reply that is also unfound as
// the comment simply being gone.
func (c *Client) DeleteReviewComment(ctx context.Context, repo Repo, id int64) error {
	path := fmt.Sprintf("/repos/%s/%s/pulls/comments/%d", escape(repo.Owner), escape(repo.Name), id)
	if err := c.do(ctx, "DELETE", path, nil, nil); err != nil {
		return fmt.Errorf("deleting review comment %d on %s: %w", id, repo, err)
	}
	return nil
}

func derefOr(p *int, fallback int) int {
	if p == nil {
		return fallback
	}
	return *p
}
