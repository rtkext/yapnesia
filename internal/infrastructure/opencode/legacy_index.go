package opencode

import (
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
)

type legacyIndexOwner struct {
	Project   string
	Published bool
}

func (r *SessionRepository) walkLegacyIndexPage(ctx context.Context, pos *indexPosition, limit int, includeAncestors bool, visit func(indexCandidate) (bool, error)) (bool, error) {
	if pos.Project != "" && !legacyID(pos.Project) || len(pos.AncestorIDs) > 0 && !legacyID(pos.AncestorProject) {
		return false, errors.New("invalid OpenCode legacy index position")
	}
	for _, id := range pos.AncestorIDs {
		if !legacyID(id) {
			return false, errors.New("invalid OpenCode legacy index ancestry")
		}
	}
	root, err := (legacyHistory{path: r.legacyRoot}).open(ctx)
	if err != nil || root == nil {
		return false, err
	}
	defer root.Close()
	if pos.Owners == nil {
		pos.Owners = make(map[string]legacyIndexOwner)
	}
	// Ordered directory metadata is the keyset. Only examine/decode the
	// candidates inside this page; no parsed session inventory is needed.
	projects, err := legacyDir(ctx, root, "session")
	if err != nil {
		return false, err
	}
	start := sort.Search(len(projects), func(i int) bool { return projects[i].Name() >= pos.Project })
	for _, project := range projects[start:] {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if !project.IsDir() || !legacyID(project.Name()) {
			continue
		}
		resume := project.Name() == pos.Project
		if !resume {
			pos.Project, pos.After, pos.AncestorProject, pos.AncestorIDs = project.Name(), "", "", nil
		}
		dir := filepath.Join("session", pos.Project)
		records, err := legacyDir(ctx, root, dir)
		if err != nil {
			return false, err
		}
		if len(records) == 0 && !resume && len(pos.AncestorIDs) == 0 {
			limit--
		}
		i := sort.Search(len(records), func(i int) bool { return records[i].Name() > pos.After })
		for limit > 0 && (i < len(records) || len(pos.AncestorIDs) > 0) {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			limit--
			ancestor := len(pos.AncestorIDs) > 0
			var id string
			if ancestor {
				id = pos.AncestorIDs[len(pos.AncestorIDs)-1]
			} else {
				entry := records[i]
				i++
				id = legacyRecordName(entry)
				pos.After = entry.Name()
			}
			parent, project, err := pos.visitLegacyIndexCandidate(ctx, root, id, ancestor, visit)
			if err != nil {
				return false, err
			}
			if includeAncestors && legacyID(parent) && parent != id && !slices.Contains(pos.AncestorIDs, parent) {
				if !ancestor {
					pos.AncestorIDs = []string{id}
				}
				pos.AncestorProject = project
				pos.AncestorIDs = append(pos.AncestorIDs, parent)
			} else {
				pos.AncestorProject, pos.AncestorIDs = "", nil
			}
		}
		if limit == 0 {
			return true, nil
		}
	}
	return false, ctx.Err()
}

func (pos *indexPosition) visitLegacyIndexCandidate(ctx context.Context, root *os.Root, id string, ancestor bool, visit func(indexCandidate) (bool, error)) (parent, project string, err error) {
	if id == "" {
		return "", "", nil
	}
	project = pos.Project
	if ancestor {
		project = pos.AncestorProject
	}
	if owner, found := pos.Owners[id]; found {
		if owner.Published || !ancestor && owner.Project != project {
			return "", "", nil
		}
		project = owner.Project
		if !legacyID(project) {
			return "", "", errors.New("invalid OpenCode legacy index owner")
		}
	}
	// shortcut: an ancestor without a known owner is only resolved in the
	// child's project; add a lookup index to resolve still-unseen projects.
	dir := filepath.Join("session", project)
	if project != pos.Project {
		info, err := root.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) || err == nil && !info.IsDir() {
			return "", "", nil
		}
		if err != nil {
			return "", "", err
		}
	}
	session, raw, _ := legacyJSON[legacySession](ctx, root, filepath.Join(dir, id+".json"))
	if raw == nil || !session.matches(id, project) {
		return "", "", nil
	}
	session.digest = sha256.Sum256(raw)
	published, err := visit(indexCandidate{root: root, session: session, id: id, ancestor: ancestor})
	if err != nil {
		return "", "", err
	}
	// Remember even invisible owners: another project's copy must not replace them.
	pos.Owners[id] = legacyIndexOwner{Project: project, Published: published}
	if !published {
		return "", "", nil
	}
	return session.ParentID, project, nil
}
