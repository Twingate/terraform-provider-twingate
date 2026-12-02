package providerdata

import "sync"

// AccessRegistry tracks, for the lifetime of one provider process, which Groups are
// granted access to which Resources and by whom. Two Terraform resources cannot read
// each other's configuration or state, so this is the only way the provider can see
// that the same grant is being written twice.
//
// It answers two different questions, so it keeps two sets:
//
//   - inline: pairs that a twingate_resource grants through its own access_group
//     blocks, declared while planning. Terraform plans a twingate_resource before any
//     twingate_resource_access that references its id, because the reference is a
//     dependency edge, so these are complete by the time a grant is planned.
//
//   - claimed: pairs that a twingate_resource_access is creating. There is no
//     dependency between two grants, so they are planned and applied in any order and
//     in parallel; claiming at create time is what makes the first one win
//     deterministically instead of both reading the API before either writes.
type AccessRegistry struct {
	mu            sync.Mutex
	inline        map[accessPair]bool
	claimed       map[accessPair]bool
	authoritative map[string]bool
}

func NewAccessRegistry() *AccessRegistry {
	return &AccessRegistry{
		inline:        make(map[accessPair]bool),
		claimed:       make(map[accessPair]bool),
		authoritative: make(map[string]bool),
	}
}

// accessPair identifies a grant: a Group on a Resource.
type accessPair struct {
	resourceID, groupID string
}

func accessKey(resourceID, groupID string) accessPair {
	return accessPair{resourceID: resourceID, groupID: groupID}
}

// DeclareInline records that resourceID grants groupID through an access_group block.
func (r *AccessRegistry) DeclareInline(resourceID, groupID string) {
	if r == nil || resourceID == "" || groupID == "" {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.inline[accessKey(resourceID, groupID)] = true
}

// DeclaredInline reports whether resourceID grants groupID through an access_group block.
func (r *AccessRegistry) DeclaredInline(resourceID, groupID string) bool {
	if r == nil || resourceID == "" || groupID == "" {
		return false
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	return r.inline[accessKey(resourceID, groupID)]
}

// Claim takes ownership of a grant for the caller, reporting false when another
// twingate_resource_access in this run already owns it. The check and the claim are a
// single atomic step so that grants applied in parallel cannot both succeed.
func (r *AccessRegistry) Claim(resourceID, groupID string) bool {
	if r == nil || resourceID == "" || groupID == "" {
		return true
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	key := accessKey(resourceID, groupID)
	if r.claimed[key] {
		return false
	}

	r.claimed[key] = true

	return true
}

// DeclareAuthoritative records whether a Resource treats its own access_group blocks
// as the whole access list, which is declared while planning for the same reason the
// inline grants are.
func (r *AccessRegistry) DeclareAuthoritative(resourceID string, authoritative bool) {
	if r == nil || resourceID == "" {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.authoritative[resourceID] = authoritative
}

// IsAuthoritative reports whether the Resource is authoritative, and whether that is
// known at all: a Resource planned in another run, or not managed by this
// configuration, has not declared anything. The second value distinguishes "declared
// as not authoritative" from "never declared".
func (r *AccessRegistry) IsAuthoritative(resourceID string) (bool, bool) {
	if r == nil || resourceID == "" {
		return false, false
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	authoritative, known := r.authoritative[resourceID]

	return authoritative, known
}
