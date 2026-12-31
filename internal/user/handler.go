package user

import (
	"net/http"

	"github.com/google/uuid"
	"github.com/juanMaAV92/go-utils/pagination"
	"github.com/juanMaAV92/go-utils/web"
)

type createRequest struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Age   int32  `json:"age"`
}

type updateRequest struct {
	createRequest
	Version *int64 `json:"version"` // optional: if given it must be the current one
}

func (r createRequest) changes() Changes { return Changes(r) }

type response struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Version   int64     `json:"version"`
	AccountID *string   `json:"account_id"`
}

func toResponse(u User) response {
	return response{ID: u.ID, Name: u.Name, Email: u.Email, Version: u.Version, AccountID: u.AccountID}
}

type handler struct{ users *Service }

// Routes adds the routes of the users with handle.
func Routes(handle func(pattern string, h web.Handler), users *Service) {
	h := handler{users}
	handle("POST /users", h.create)
	handle("GET /users", h.list)
	handle("GET /users/{id}", h.get)
	handle("PUT /users/{id}", h.update)
	handle("POST /users/{id}/account", h.linkAccount)
	handle("GET /users/{id}/profile", h.profile)
}

func (h handler) create(w http.ResponseWriter, r *http.Request) error {
	in, err := web.Bind[createRequest](r)
	if err != nil {
		return err
	}
	return answer(w, http.StatusCreated)(h.users.Create(r.Context(), in.changes()))
}

func (h handler) get(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	return answer(w, http.StatusOK)(h.users.Get(r.Context(), id))
}

func (h handler) update(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	in, err := web.Bind[updateRequest](r)
	if err != nil {
		return err
	}
	return answer(w, http.StatusOK)(h.users.Update(r.Context(), id, in.changes(), in.Version))
}

func (h handler) linkAccount(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	return answer(w, http.StatusOK)(h.users.LinkAccount(r.Context(), id))
}

type profileResponse struct {
	User        response            `json:"user"`
	Account     *accountResponse    `json:"account"` // null while there is none
	Preferences preferencesResponse `json:"preferences"`
}

type accountResponse struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

type preferencesResponse struct {
	Email bool `json:"email"`
	Push  bool `json:"push"`
}

func (h handler) profile(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	p, err := h.users.Profile(r.Context(), id)
	if err != nil {
		return err
	}
	out := profileResponse{User: toResponse(p.User), Preferences: preferencesResponse(p.Preferences)}
	if p.Account != nil {
		out.Account = new(accountResponse(*p.Account))
	}
	return web.JSON(w, http.StatusOK, out)
}

func (h handler) list(w http.ResponseWriter, r *http.Request) error {
	params, err := pagination.FromQuery(r.URL.Query(), pagination.WithLimits(10, 100))
	if err != nil {
		return err
	}
	page, err := h.users.List(r.Context(), params)
	if err != nil {
		return err
	}
	data := make([]response, len(page.Data))
	for i, u := range page.Data {
		data[i] = toResponse(u)
	}
	return web.JSON(w, http.StatusOK, pagination.NewPage(data, page.Meta.Total, params))
}

// answer writes the user that an operation returned, or passes its error on.
func answer(w http.ResponseWriter, status int) func(User, error) error {
	return func(u User, err error) error {
		if err != nil {
			return err
		}
		return web.JSON(w, status, toResponse(u))
	}
}

// pathID reads {id}. No user can have an id that is not a UUID, so it is not found.
func pathID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || len(r.PathValue("id")) != len(uuid.UUID{}.String()) { // Parse accepts other spellings
		return uuid.UUID{}, errNotFound(r.PathValue("id"))
	}
	return id, nil
}
