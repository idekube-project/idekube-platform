package mockscm

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// repository finds owner/name if login (empty when anonymous) may read it.
func (s *Server) repository(owner, name, login string) *Repository {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, repo := range s.repos {
		if repo.Owner == owner && repo.Name == name && readable(repo, login) {
			return repo
		}
	}
	return nil
}

func (s *Server) repositoryByID(id int64, login string) *Repository {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, repo := range s.repos {
		if repo.ID == id && readable(repo, login) {
			return repo
		}
	}
	return nil
}

// repositories lists, in insertion order, the repositories login owns or is a member of, or, unless membership, every
// repository login may read.
func (s *Server) repositories(login string, membership bool) []*Repository {
	s.mu.Lock()
	defer s.mu.Unlock()
	var repos []*Repository
	for _, repo := range s.repos {
		member := repo.Owner == login || slices.Contains(repo.Members, login)
		if member || (!membership && readable(repo, login)) {
			repos = append(repos, repo)
		}
	}
	return repos
}

func readable(repo *Repository, login string) bool {
	return !repo.Private || (login != "" && (repo.Owner == login || slices.Contains(repo.Members, login)))
}

// page is one page of a listing; numbers start at 1 and last is at least 1.
type page struct {
	number, perPage, last int
}

// paginate reads page and per_page and returns the items on the page.
func paginate[T any](r *http.Request, items []T, defaultPerPage int) ([]T, page, error) {
	p := page{number: 1, perPage: defaultPerPage}
	for name, target := range map[string]*int{"page": &p.number, "per_page": &p.perPage} {
		if raw := r.URL.Query().Get(name); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 {
				return nil, page{}, fmt.Errorf("%s must be a positive integer", name)
			}
			*target = n
		}
	}
	p.perPage = min(p.perPage, maxPerPage)
	p.last = max(1, (len(items)+p.perPage-1)/p.perPage)
	start := min(len(items), (p.number-1)*p.perPage)
	return items[start:min(len(items), start+p.perPage)], p, nil
}

// linkHeader is the RFC 8288 Link header that GitHub and GitLab send with listings.
func (s *Server) linkHeader(r *http.Request, p page) string {
	link := func(n int, rel string) string {
		query := r.URL.Query()
		query.Set("page", strconv.Itoa(n))
		query.Set("per_page", strconv.Itoa(p.perPage))
		return fmt.Sprintf(`<%s%s?%s>; rel=%q`, s.base, r.URL.EscapedPath(), query.Encode(), rel)
	}
	var links []string
	if p.number < p.last {
		links = append(links, link(p.number+1, "next"), link(p.last, "last"))
	}
	if p.number > 1 {
		links = append(links, link(p.number-1, "prev"), link(1, "first"))
	}
	return strings.Join(links, ", ")
}
