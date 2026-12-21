package media

import (
	"context"
	"errors"
	"fmt"
)

// ErrNotVideo is a poster for a file that is not a video.
var ErrNotVideo = errors.New("media: not a video")

// Text is a file's alt text, caption and credit in one language.
type Text struct{ Alt, Caption, Credit string }

// UploadPoster uploads in (an image: JPEG, PNG or WebP, else ErrUnsupported) as the poster frame of
// the site's video pid and links it, returning the video and the poster. The same bytes as a live image
// of the site link that image instead; fresh reports whether the poster is a new file. A pid the site
// does not have is ErrNotFound, another kind ErrNotVideo; both are checked before anything is stored.
func (s *Store) UploadPoster(ctx context.Context, pid string, in UploadInput) (video, poster Item, fresh bool, err error) {
	video, err = s.Get(ctx, in.SiteID, pid)
	if err != nil {
		return Item{}, Item{}, false, err
	}
	if video.Kind != KindVideo || video.Trashed() {
		return Item{}, Item{}, false, ErrNotVideo
	}
	poster, err = s.upload(ctx, in, KindImage)
	var dup *DuplicateError
	switch {
	case errors.As(err, &dup):
		poster = dup.Existing
	case err != nil:
		return Item{}, Item{}, false, err
	default:
		fresh = true
	}
	now := bump(s.now(), video.UpdatedAt)
	if _, err := s.db.ExecContext(ctx, `UPDATE core_media SET poster_id = ?, updated_at = ?, updated_by = ?, updated_by_token = ? WHERE id = ?`,
		poster.ID, now.Format(timeFormat), nullInt(in.By), tokenOf(ctx), video.ID); err != nil {
		return Item{}, Item{}, false, fmt.Errorf("media: poster of %s: %w", pid, err)
	}
	video.PosterID, video.UpdatedAt, video.UpdatedBy = poster.ID, now, in.By
	return video, poster, fresh, nil
}
