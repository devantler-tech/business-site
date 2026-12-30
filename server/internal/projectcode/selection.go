package projectcode

import (
	"context"
	"time"
)

// Work is one unfinished change that a paid project's customer is owed.
type Work struct {
	Revision, Purpose string
	Review            bool
}

// Selection names the revisions of one download. They stay the same when a branch moves.
type Selection struct {
	Revision string
	Work     []Work
	Omitted  bool // some work was left out
}

// SelectWork names what ExportWithWork would pack now. It packs the finished code once and
// throws it away, so a selection is only given when that part can be collected.
func (c *Client) SelectWork(ctx context.Context, repository string, paidIDs []string, pulls []int) (Selection, error) {
	ctx, cancel := context.WithTimeout(ctx, exportTime)
	defer cancel()
	source, done, err := c.openWork(ctx, repository, paidIDs, pulls)
	if err != nil {
		return Selection{}, err
	}
	defer done()
	selection, err := source.selection(ctx, paidIDs, pulls)
	if err != nil {
		return Selection{}, err
	}
	if _, _, _, err := source.pack(ctx, nil, false); err != nil || ctx.Err() != nil {
		return Selection{}, ErrUnavailable
	}
	return selection, nil
}

// ExportSelection packs the revisions of an earlier selection, wherever the branches are now.
// Work that can no longer be read is left out, and the archive and the answer say so.
func (c *Client) ExportSelection(ctx context.Context, repository string, selection Selection) (archive []byte, workRevisions []string, omitted bool, err error) {
	if !revisionName.MatchString(selection.Revision) {
		return nil, nil, false, ErrUnavailable
	}
	for _, work := range selection.Work {
		if _, known := workPurposes[work.Purpose]; !known || !revisionName.MatchString(work.Revision) {
			return nil, nil, false, ErrUnavailable
		}
	}
	ctx, cancel := context.WithTimeout(ctx, exportTime)
	defer cancel()
	source, done, err := c.openWork(ctx, repository, nil, nil)
	if err != nil {
		return nil, nil, false, err
	}
	defer done()
	source.base = selection.Revision
	archive, workRevisions, omitted, err = source.pack(ctx, selection.Work, selection.Omitted)
	if err != nil || ctx.Err() != nil {
		return nil, nil, false, ErrUnavailable
	}
	return archive, workRevisions, omitted, nil
}

// exportTime bounds the reading and packing of one project.
const exportTime = 2 * time.Minute

// openWork checks the input, takes the client's only turn and reads the default revision.
// The caller gives the turn back.
func (c *Client) openWork(ctx context.Context, repository string, paidIDs []string, pulls []int) (*workSource, func(), error) {
	if ctx.Err() != nil || !repositoryName.MatchString(repository) || (len(paidIDs) == 0 && len(pulls) > 0) {
		return nil, nil, ErrUnavailable
	}
	for _, id := range paidIDs {
		if !workID.MatchString(id) {
			return nil, nil, ErrUnavailable
		}
	}
	if !c.takeTurn(ctx) {
		return nil, nil, ErrUnavailable
	}
	token, head, err := c.begin(ctx, repository)
	if err != nil {
		c.releaseTurn()
		return nil, nil, ErrUnavailable
	}
	return &workSource{c, token, "/repos/" + repository + "/", head, maxArchive}, c.releaseTurn, nil
}

func (s *workSource) selection(ctx context.Context, paidIDs []string, pulls []int) (Selection, error) {
	work, omitted, err := s.selectWork(ctx, paidIDs, pulls)
	if err != nil {
		return Selection{}, ErrUnavailable
	}
	return Selection{s.base, work, omitted}, nil
}
