package user

import (
	"time"

	"gorm.io/gorm"
)

// User is the persisted user entity.
//
// The gorm tags describe how go-utils/database maps it to the `users` table.
// DeletedAt enables soft deletes — rows are flagged, not physically removed.
type User struct {
	ID        string         `gorm:"column:id;primaryKey" json:"id"`
	Name      string         `gorm:"column:name;not null" json:"name"`
	Email     string         `gorm:"column:email;not null" json:"email"`
	CreatedAt time.Time      `gorm:"column:created_at;autoCreateTime" json:"created_at"`
	UpdatedAt time.Time      `gorm:"column:updated_at;autoUpdateTime" json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"column:deleted_at;index" json:"-"`
}

// TableName maps the entity to the users table.
func (User) TableName() string { return "users" }
