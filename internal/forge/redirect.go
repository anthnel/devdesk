package forge

import (
	"context"
	"errors"

	"github.com/anthnel/devdesk/internal/sameorigin"
)

// What the user reads when a backend refused a redirect (DEVDESK-1075).
const (
	RedirectedCause       = "the forge redirected this request to another address: set the context's forge URL to its final address"
	RedirectedChangeCause = "the forge redirected this change and DevDesk did not repeat it: refresh and try again"
)

var (
	// ErrRedirected is a request redirected to another origin.
	ErrRedirected = errors.New(RedirectedCause)
	// ErrRedirectedChange is a write redirected on the forge's own origin.
	ErrRedirectedChange = errors.New(RedirectedChangeCause)
)

// GuardRedirects words a refused redirect. The sentinel replaces the whole
// error: what the SDKs wrap around the refusal names the addresses.
func GuardRedirects(f Forge) Forge { return redirectGuard{f} }

type redirectGuard struct{ Forge }

func redirectError(err error) error {
	var refused *sameorigin.RefusedError
	switch {
	case !errors.As(err, &refused):
		return err
	case refused.Change:
		return ErrRedirectedChange
	default:
		return ErrRedirected
	}
}

func (g redirectGuard) CurrentUser(ctx context.Context) (User, error) {
	user, err := g.Forge.CurrentUser(ctx)
	return user, redirectError(err)
}

func (g redirectGuard) RootNamespaces(ctx context.Context, opts BrowseOptions) ([]Namespace, error) {
	namespaces, err := g.Forge.RootNamespaces(ctx, opts)
	return namespaces, redirectError(err)
}

func (g redirectGuard) Children(ctx context.Context, namespaceID string, opts BrowseOptions) (Children, error) {
	children, err := g.Forge.Children(ctx, namespaceID, opts)
	return children, redirectError(err)
}

func (g redirectGuard) CreateNamespace(ctx context.Context, spec NewNamespace) (Namespace, error) {
	namespace, err := g.Forge.CreateNamespace(ctx, spec)
	return namespace, redirectError(err)
}

func (g redirectGuard) CreateRepository(ctx context.Context, spec NewRepository) (Repository, error) {
	repository, err := g.Forge.CreateRepository(ctx, spec)
	return repository, redirectError(err)
}

func (g redirectGuard) InitialCommit(ctx context.Context, repositoryID string, files []FileChange) error {
	return redirectError(g.Forge.InitialCommit(ctx, repositoryID, files))
}

func (g redirectGuard) DeleteNamespace(ctx context.Context, ns Namespace, permanently bool) error {
	return redirectError(g.Forge.DeleteNamespace(ctx, ns, permanently))
}

func (g redirectGuard) DeleteRepository(ctx context.Context, repo Repository, permanently bool) error {
	return redirectError(g.Forge.DeleteRepository(ctx, repo, permanently))
}

func (g redirectGuard) DashboardStats(ctx context.Context, user User) (DashboardStats, error) {
	stats, err := g.Forge.DashboardStats(ctx, user)
	return stats, redirectError(err)
}

func (g redirectGuard) MergedCIConfig(ctx context.Context, repoID, ref string) (string, error) {
	config, err := g.Forge.MergedCIConfig(ctx, repoID, ref)
	return config, redirectError(err)
}
