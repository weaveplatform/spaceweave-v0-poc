package catalog

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
	"github.com/weaveplatform/spaceweave/internal/floorplans/core"
)

// Delete removes a plan: its catalogue entry, its folder, and the drawing
// it was imported from if that is still in the inbox unchanged. The folder
// is renamed aside under the lock and removed after, so a reader never
// sees an entry whose files are half gone, and a failed catalogue write
// puts it back.
func (s *Store) Delete(id string) error { return s.delete(context.Background(), id) }

func (s *Store) delete(ctx context.Context, id string) error {
	var title string
	dir := s.PlanDir(id)
	trash := filepath.Join(s.Dir, ".deleted-"+id+"-"+strconv.FormatInt(s.Now().UnixNano(), 36))
	moved := false
	err := s.Update(func(c *Catalog) error {
		e, err := c.find(id)
		if err != nil {
			return err
		}
		title = e.Title
		if err := core.Deletable(e); err != nil {
			return err //nolint:wrapcheck // lifecycle errors identify the plan
		}
		if err := s.forgetInbox(e.Original, e.SHA256); err != nil {
			return err
		}
		switch err := os.Rename(dir, trash); {
		case err == nil:
			moved = true
		case !errors.Is(err, fs.ErrNotExist): // an entry without a folder still goes
			return fmt.Errorf("delete %s: %w", id, err)
		}
		c.Plans = slices.DeleteFunc(c.Plans, func(p Entry) bool { return p.ID == id })
		return nil
	})
	if err != nil {
		if moved {
			_ = os.Rename(trash, dir) //nolint:errcheck // best effort; the entry still names it
		}
		return err
	}
	s.publish(ctx, api.EventPlanDeleted, api.PlanEvent{Plan: id, Title: title})
	if moved {
		if err := os.RemoveAll(trash); err != nil {
			return fmt.Errorf("delete %s: the plan is gone but its files remain in %s: %w", id, trash, err)
		}
	}
	return nil
}

// forgetInbox removes the inbox file a plan was imported from. A file of
// that name with other content is another drawing, and stays.
func (s *Store) forgetInbox(name, sha string) error {
	if s.Inbox == "" || name == "" || filepath.Base(name) != name {
		return nil
	}
	path := filepath.Join(s.Inbox, name)
	sum, err := hashFile(path)
	if err != nil || sum != sha {
		return nil //nolint:nilerr // gone, unreadable or replaced: not this plan's to remove
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s from the inbox: %w", name, err)
	}
	return nil
}
