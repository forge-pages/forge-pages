package wire

// The only handwritten part of this package: methods can't be declared outside of it.

// Ref is the identity as <forge host>/<username>.
func (i Identity) Ref() string { return i.Forge + "/" + i.Username }

// RepoRef is the project's repository as <host>/<owner>/<repo>.
func (p Project) RepoRef() string { return p.Forge + "/" + p.Repo }

// CanWrite reports whether the caller may deploy-manage the project (previews, rollbacks).
func (p Project) CanWrite() bool { return p.Permission == "write" || p.IsAdmin() }

// IsAdmin reports whether the caller administers the project's repository.
func (p Project) IsAdmin() bool { return p.Permission == "admin" }
