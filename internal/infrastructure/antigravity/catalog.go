package antigravity

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionfiles"
)

type catalog struct {
	root *os.Root
	db   *sql.DB
	dir  string
	cli  *catalog
}

func (r *Repository) openCatalog(ctx context.Context) (*catalog, error) {
	c, err := openStore(ctx, r.home)
	if c != nil && r.source == entity.SessionSourceAntigravity {
		// An unavailable CLI catalog must not hide otherwise readable desktop history.
		c.cli, _ = openStore(ctx, r.cliHome)
	}
	return c, err
}

func openStore(ctx context.Context, home string) (*catalog, error) {
	if err := ctx.Err(); err != nil || home == "" {
		return nil, err
	}
	root, err := os.OpenRoot(home)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c := &catalog{root: root}
	opened := false
	defer func() {
		if !opened {
			c.close()
		}
	}()
	info, err := regularFile(root, catalogFile)
	if err != nil || info == nil {
		return nil, err
	}
	c.dir, err = os.MkdirTemp("", "yapnesia-antigravity-")
	if err != nil {
		return nil, err
	}
	if err := copyCatalog(ctx, root, c.dir); err != nil {
		return nil, err
	}
	filename := filepath.ToSlash(filepath.Join(c.dir, catalogFile))
	if runtime.GOOS == "windows" && !strings.HasPrefix(filename, "/") {
		filename = "/" + filename
	}
	dsn := url.URL{Scheme: "file", Path: filename,
		RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=trusted_schema(0)"}
	c.db, err = sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	opened = true
	return c, nil
}

func (c *catalog) close() {
	if c.db != nil {
		_ = c.db.Close()
	}
	if c.cli != nil {
		c.cli.close()
	}
	if c.dir != "" {
		_ = os.RemoveAll(c.dir)
	}
	_ = c.root.Close()
}

const maxCatalogSnapshot = 256 << 20

func copyCatalog(ctx context.Context, root *os.Root, dest string) error {
	// SQLite can create sidecars even in mode=ro; let it do that only on the private copy.
	// shortcut: copy on open; switch to a confined read-only WAL VFS if catalogs become large.
	names := [...]string{catalogFile, catalogFile + "-wal", catalogFile + "-journal"}
	var before [len(names)]fs.FileInfo
	var size int64
	for i, name := range names {
		info, err := regularFile(root, name)
		if err != nil {
			return err
		}
		before[i] = info
		if info != nil {
			if info.Size() > maxCatalogSnapshot-size {
				return errors.New("Antigravity catalog snapshot exceeds 256 MiB")
			}
			size += info.Size()
		}
	}
	if before[0] == nil || before[2] != nil {
		return errors.New("Antigravity catalog unavailable or has a pending rollback journal")
	}
	for i, name := range names[:2] {
		if before[i] == nil {
			continue
		}
		if err := copyCatalogFile(ctx, root, dest, name, before[i]); err != nil {
			return err
		}
	}
	for i, name := range names {
		after, err := regularFile(root, name)
		if err != nil {
			return err
		}
		if !sameFileVersion(before[i], after) {
			return errors.New("Antigravity catalog changed during snapshot")
		}
	}
	return ctx.Err()
}

func sameFileVersion(a, b fs.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func copyCatalogFile(ctx context.Context, root *os.Root, dest, name string, before fs.FileInfo) error {
	src, info, err := sessionfiles.OpenRegular(root, name)
	if err != nil {
		return err
	}
	defer src.Close()
	if !sameFileVersion(before, info) {
		return errors.New("Antigravity catalog changed before snapshot")
	}
	out, err := os.OpenFile(filepath.Join(dest, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(contextReader{ctx, src}, before.Size()))
	if err == nil && n != before.Size() {
		err = io.ErrUnexpectedEOF
	}
	return errors.Join(err, out.Close())
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
