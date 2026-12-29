package bangumi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/HHim8826/kanade/server/internal/db"
)

// Bangumi's API can take half a minute to answer. What it last said of a linked person's
// collections is kept (the table bangumi_kept), to be shown at once while it is asked again, and
// each thing is asked once at a time: those who ask meanwhile share the answer.

const (
	// Recent is how long what is kept is shown without asking again.
	Recent = time.Minute
	// answerIn is how long an answer is waited for, and longest the whole of something asked apart.
	answerIn = 45 * time.Second
	longest  = time.Minute
	// tagsRecent is how long the tags people put on a subject are taken as they were.
	tagsRecent = 7 * 24 * time.Hour
)

// keep keeps what Bangumi said to a person asked at (ms), unless something asked, or saved, later
// is kept (not counting a time still to come: the clock was ahead then); nor for a link undone or made
// again since.
func (a *Accounts) keep(ctx context.Context, s *Session, at int64, said map[string]any) error {
	tx, err := a.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for key, v := range said {
		data, err := json.Marshal(v)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO bangumi_kept (user_id, key, data, read_at)
			SELECT ?1, ?2, ?3, ?4 WHERE EXISTS (SELECT 1 FROM bangumi_links WHERE user_id = ?1 AND linked_at = ?5)
			ON CONFLICT (user_id, key) DO UPDATE SET data = excluded.data, read_at = excluded.read_at
			WHERE excluded.read_at >= bangumi_kept.read_at OR bangumi_kept.read_at > ?6`, s.user, key, string(data), at, s.linkedAt, db.Now()+aheadMS); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// aheadMS is how far ahead a time kept may be, for the clock being put right by a little.
const aheadMS = 60_000

// recall reads what is kept under key into v, and says when it was asked (ms; 0: nothing kept); what
// was asked while the clock was ahead is too old to go by.
func (a *Accounts) recall(ctx context.Context, user int64, key string, v any) int64 {
	var data string
	var at int64
	if a.DB.QueryRowContext(ctx, `SELECT data, read_at FROM bangumi_kept WHERE user_id = ? AND key = ?`, user, key).Scan(&data, &at) != nil ||
		json.Unmarshal([]byte(data), v) != nil {
		return 0
	}
	if now := db.Now(); at > now+aheadMS {
		at = now - tagsRecent.Milliseconds()
	}
	return at
}

func subjectKey(id int64) string { return fmt.Sprintf("s/%d", id) }

// slim is a collection as it is kept: of its subject, what a list shows.
func slim(c Collection) Collection {
	if c.Subject != nil {
		s := *c.Subject
		s.ShortSummary, s.Summary, s.Tags = "", "", nil
		c.Subject = &s
	}
	return c
}

// Known is how a person collected a subject as last told (nil: not collected), and when that was
// asked (ms; 0: never).
func (a *Accounts) Known(ctx context.Context, user, subject int64) (*Collection, int64) {
	var c *Collection
	at := a.recall(ctx, user, subjectKey(subject), &c)
	return c, at
}

// asking is a question on its way to Bangumi for a linked person.
type asking struct {
	done chan struct{}
	said any
	err  error
}

type askKey struct {
	user, linkedAt int64
	what           string
}

// ask has f ask Bangumi something, unless it is being asked already, and waits for the answer while
// ctx lasts. f goes on for up to limit even when nobody waits any more, to keep what it is told.
func (a *Accounts) ask(ctx context.Context, s *Session, what string, limit time.Duration, f func(context.Context) (any, error)) (any, error) {
	key := askKey{s.user, s.linkedAt, what}
	a.mu.Lock()
	q := a.asked[key]
	if q == nil {
		q = &asking{done: make(chan struct{})}
		a.asked[key] = q
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			defer cancel()
			if q.said, q.err = f(ctx); q.err != nil && ctx.Err() != nil {
				q.err = fmt.Errorf("%w (%v)", ErrUnavailable, q.err)
			}
			a.mu.Lock()
			if a.asked[key] == q {
				delete(a.asked, key)
			}
			a.mu.Unlock()
			close(q.done)
		}()
	}
	a.mu.Unlock()
	select {
	case <-q.done:
		return q.said, q.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Read asks Bangumi how a person collected a subject (nil: not collected), and says when it was
// asked (ms).
func (a *Accounts) Read(ctx context.Context, s *Session, subject int64) (*Collection, int64, error) {
	type told struct {
		col *Collection
		at  int64
	}
	said, err := a.ask(ctx, s, subjectKey(subject), longest, func(ctx context.Context) (any, error) {
		at := db.Now()
		c, err := a.Client.Collection(ctx, s.Access, s.Username, subject)
		if err != nil {
			return nil, err
		}
		if c != nil {
			c.Subject = nil
		}
		a.keep(ctx, s, at, map[string]any{subjectKey(subject): c})
		return told{c, at}, nil
	})
	if err != nil {
		return nil, 0, err
	}
	t := said.(told)
	return t.col, t.at, nil
}

// Save writes a change to how a person collected a subject, and says how it is collected now:
// what it was as last told, changed. It goes on when ctx ends (the page closed).
func (a *Accounts) Save(ctx context.Context, s *Session, subject int64, ch CollectionChange) (*Collection, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), longest)
	defer cancel()
	if err := a.Client.SetCollection(ctx, s.Access, subject, ch); err != nil {
		return nil, err
	}
	// An answer on its way is from before the change: it is not kept, and nobody new waits for it.
	a.mu.Lock()
	delete(a.asked, askKey{s.user, s.linkedAt, subjectKey(subject)})
	a.mu.Unlock()
	c, _ := a.Known(ctx, s.user, subject)
	if c == nil {
		c = &Collection{SubjectID: subject, Tags: []string{}}
	}
	if ch.Type != nil {
		c.Type = *ch.Type
	}
	if ch.Rate != nil {
		c.Rate = *ch.Rate
	}
	if ch.Comment != nil {
		c.Comment = *ch.Comment
	}
	if ch.Private != nil {
		c.Private = *ch.Private
	}
	if ch.Tags != nil {
		added := []string{}
		for _, t := range *ch.Tags {
			if !slices.Contains(c.Tags, t) {
				added = append(added, t)
			}
		}
		c.Tags = *ch.Tags
		a.tagged(ctx, s, added)
	}
	return c, a.keep(ctx, s, db.Now(), map[string]any{subjectKey(subject): c})
}

// ---- pages of a person's collections ----

func pageKey(typ, offset int) string { return fmt.Sprintf("p/%d/%d", typ, offset) }

// KnownPage is a page of a person's music collections of a type (0: all) from offset, as last told
// (nil: never), and when that was asked: with what was saved or read of its subjects since.
func (a *Accounts) KnownPage(ctx context.Context, user int64, typ, offset int) (*CollectionPage, int64) {
	var p *CollectionPage
	at := a.recall(ctx, user, pageKey(typ, offset), &p)
	if at == 0 || p == nil {
		return nil, 0
	}
	now := []Collection{}
	for _, c := range p.Data {
		if k, since := a.Known(ctx, user, c.SubjectID); since > at {
			if k == nil || (typ > 0 && k.Type != typ) {
				p.Total--
				continue
			}
			k.Subject, c = c.Subject, *k
		}
		now = append(now, c)
	}
	p.Data = now
	return p, at
}

// ReadPage asks Bangumi for a page of a person's music collections, and says when.
func (a *Accounts) ReadPage(ctx context.Context, s *Session, typ, limit, offset int) (*CollectionPage, int64, error) {
	at := db.Now()
	said, err := a.ask(ctx, s, pageKey(typ, offset), longest, func(ctx context.Context) (any, error) {
		at := db.Now()
		p, err := a.Client.Collections(ctx, s.Access, s.Username, Music, typ, limit, offset)
		if err != nil {
			return nil, err
		}
		of := collected(p)
		of[pageKey(typ, offset)] = p
		a.keep(ctx, s, at, of)
		return p, nil
	})
	if err != nil {
		return nil, 0, err
	}
	return said.(*CollectionPage), at, nil
}

// collected is what a page of collections says of each of its subjects.
func collected(p *CollectionPage) map[string]any {
	said := map[string]any{}
	for i := range p.Data {
		p.Data[i] = slim(p.Data[i])
		c := p.Data[i]
		c.Subject = nil
		said[subjectKey(c.SubjectID)] = c
	}
	return said
}

// ---- tags to pick from ----

// KnownTags are the tags people put on a subject and the person's own, as last told.
func (a *Accounts) KnownTags(ctx context.Context, user, subject int64) (subjects, own []string) {
	a.recall(ctx, user, fmt.Sprintf("t/%d", subject), &subjects)
	count := map[string]int{}
	a.recall(ctx, user, "tags", &count)
	return append([]string{}, subjects...), mostUsed(count)
}

// SubjectTags are the tags people put on a subject, the most used first, asked when not known lately.
func (a *Accounts) SubjectTags(ctx context.Context, s *Session, subject int64) ([]string, error) {
	key := fmt.Sprintf("t/%d", subject)
	tags := []string{}
	if at := a.recall(ctx, s.user, key, &tags); at > 0 && time.Since(time.UnixMilli(at)) < tagsRecent {
		return tags, nil
	}
	said, err := a.ask(ctx, s, key, longest, func(ctx context.Context) (any, error) {
		at := db.Now()
		sub, err := a.Client.Subject(ctx, subject)
		if err != nil {
			return nil, err
		}
		tags := []string{}
		for _, t := range sub.Tags {
			if len(tags) < 15 && !strings.ContainsAny(t.Name, " \t") {
				tags = append(tags, t.Name)
			}
		}
		a.keep(ctx, s, at, map[string]any{key: tags})
		return tags, nil
	})
	if err != nil {
		return nil, err
	}
	return said.([]string), nil
}

// tagPages is how many pages of a person's music collections (the latest changed first) their own
// tags are gathered from: enough to know the ones they use, few enough not to hold Bangumi's
// requests up for long (review #185).
const tagPages = 4

// MyTags are the tags a person put on their music collections, the most used first: as gathered
// within ten minutes, else gathered again, waited for while ctx lasts (then: as gathered before,
// and pending says they still are being gathered).
func (a *Accounts) MyTags(ctx context.Context, s *Session) (tags []string, pending bool) {
	count := map[string]int{}
	if at := a.recall(ctx, s.user, "tags", &count); at > 0 && time.Since(time.UnixMilli(at)) < 10*time.Minute {
		return mostUsed(count), false
	}
	said, err := a.ask(ctx, s, "tags", tagPages*longest, func(ctx context.Context) (any, error) {
		at := db.Now()
		count, err := a.gather(ctx, s)
		if err != nil {
			return nil, err
		}
		a.keep(ctx, s, at, map[string]any{"tags": count})
		return count, nil
	})
	if err != nil {
		return mostUsed(count), ctx.Err() != nil
	}
	return mostUsed(said.(map[string]int)), false
}

// gather counts the tags of the person's collections: of the pages that came, when not all did.
func (a *Accounts) gather(ctx context.Context, s *Session) (map[string]int, error) {
	count := map[string]int{}
	for page := range tagPages {
		at := db.Now()
		p, err := a.Client.Collections(ctx, s.Access, s.Username, Music, 0, 50, page*50)
		if err != nil && page > 0 && !errors.Is(err, ErrAuth) {
			break
		}
		if err != nil {
			return nil, err
		}
		a.keep(ctx, s, at, collected(p))
		for _, c := range p.Data {
			for _, t := range c.Tags {
				count[t]++
			}
		}
		if (page+1)*50 >= p.Total {
			break
		}
	}
	return count, nil
}

// tagged counts tags a person just put on a collection with their own (review #185), so the next
// asking needs no gathering again; those taken off stay counted until then.
func (a *Accounts) tagged(ctx context.Context, s *Session, tags []string) {
	count := map[string]int{}
	at := a.recall(ctx, s.user, "tags", &count)
	if at == 0 || len(tags) == 0 {
		return
	}
	for _, t := range tags {
		count[t]++
	}
	a.keep(ctx, s, at, map[string]any{"tags": count})
}

func mostUsed(count map[string]int) []string {
	tags := make([]string, 0, len(count))
	for t := range count {
		tags = append(tags, t)
	}
	slices.SortFunc(tags, func(x, y string) int {
		if count[x] != count[y] {
			return count[y] - count[x]
		}
		return strings.Compare(x, y)
	})
	return tags[:min(len(tags), 30)]
}
