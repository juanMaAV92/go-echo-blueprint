package user

import "time"

// CreateUserRequest is the body for POST /users.
// The validate tags are enforced by go-utils/validator (wired as the Echo validator).
type CreateUserRequest struct {
	Name  string `json:"name" validate:"required,max=120"`
	Email string `json:"email" validate:"required,email"`
}

// UserResponse is the public representation of a user.
// Keeping it separate from the entity avoids leaking persistence details (e.g. DeletedAt).
type UserResponse struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"created_at"`
}

// ListUsersResponse is the paginated payload for GET /users.
type ListUsersResponse struct {
	Users []UserResponse `json:"users"`
	Page  int            `json:"page"`
	Limit int            `json:"limit"`
	Total int64          `json:"total"`
}

func toUserResponse(u *User) UserResponse {
	return UserResponse{
		ID:        u.ID,
		Name:      u.Name,
		Email:     u.Email,
		CreatedAt: u.CreatedAt,
	}
}
