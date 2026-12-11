package api

// The shapes below follow Vora's user API. ../vora/docs/api.md is the
// contract once written: where it differs, it wins.

// User is a person, as /me and the device flow show them. Name is the
// first name; LastName may be empty.
type User struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	LastName string `json:"last_name"`
	Email    string `json:"email"`
}

// FullName is the first and last name, as given.
func (u User) FullName() string {
	if u.Name == "" || u.LastName == "" {
		return u.Name + u.LastName
	}
	return u.Name + " " + u.LastName
}

// Me is GET /me: who the token is and the organizations it reaches.
type Me struct {
	User          User           `json:"user"`
	Token         TokenInfo      `json:"token"`
	Organizations []Organization `json:"organizations"`
}

// TokenInfo is the token's name, its access ("write" or "read"), whether
// it is an agent's, and the organization it is narrowed to ("" when it
// isn't).
type TokenInfo struct {
	Name         string `json:"name"`
	Access       string `json:"access"`
	Agent        bool   `json:"agent"`
	Organization string `json:"organization"`
	ExpiresAt    string `json:"expires_at"` // Empty for a token that never expires.
}

// Organization is one of the person's organizations, with their role
// ("admin" or "member") and its language.
type Organization struct {
	Slug   string `json:"slug"`
	Name   string `json:"name"`
	Role   string `json:"role"`
	Locale string `json:"locale"`
}

// Workspace is one workspace of an organization, as the API names it.
type Workspace struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}
