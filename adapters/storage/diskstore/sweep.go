package diskstore

import (
	"context"
	"errors"
	"io/fs"
)

// Sweep removes the temporary files that an earlier run of the server left in
// the store: every regular file of the temporary shape that does not carry
// this process's owner tag. It walks inside the confinement handle and skips
// the reserved directory. It returns the number of files removed and the
// failures it met, so a leftover it could not remove is reported, not lost.
func (p *Provider) Sweep(ctx context.Context) (int, error) {
	root, err := p.begin(ctx)
	if err != nil {
		return 0, err
	}

	defer func() { _ = root.Close() }()

	var (
		removed int
		failed  []error
	)

	walkErr := fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}

		if err != nil {
			failed = append(failed, err)

			return nil
		}

		if d.IsDir() && name == metaDir {
			return fs.SkipDir
		}

		if !d.Type().IsRegular() || !isTemp(d.Name()) || ownTemp(d.Name()) {
			return nil
		}

		if removeErr := root.Remove(name); removeErr != nil {
			failed = append(failed, removeErr)

			return nil
		}

		removed++

		return nil
	})

	return removed, errors.Join(append(failed, walkErr)...)
}
