package models

import "time"

type Post struct {
	ID             int       `json:"id"`
	UserID         int       `json:"user_id"`
	Body           string    `json:"body"`
	CreatedAt      time.Time `json:"created_at"`
	Deleted        bool      `json:"deleted"`
	DeletedByAdmin bool      `json:"deleted_by_admin"`

	Username   string  `json:"username"`
	UserAvatar *string `json:"user_avatar"`

	Files         []PostFile `json:"files"`
	LikesCount    int        `json:"likes_count"`
	CommentsCount int        `json:"comments_count"`
	ViewsCount    int        `json:"views_count"`
	LikedByMe     bool       `json:"liked_by_me"`
}

type PostFile struct {
	ID           int       `json:"id"`
	PostID       int       `json:"post_id"`
	FileURL      string    `json:"file_url"`
	FileType     string    `json:"file_type"`
	OriginalName string    `json:"original_name"`
	MimeType     string    `json:"mime_type"`
	SizeBytes    int       `json:"size_bytes"`
	CreatedAt    time.Time `json:"created_at"`
}

type Comment struct {
	ID             int64     `json:"id"`
	PostID         int64     `json:"post_id"`
	UserID         int64     `json:"user_id"`
	Body           string    `json:"body"`
	ParentID       *int64    `json:"parent_id"`
	Deleted        bool      `json:"deleted"`
	DeletedByAdmin bool      `json:"deleted_by_admin"`
	CreatedAt      time.Time `json:"created_at"`
	Username       string    `json:"username"`
	UserAvatar     *string   `json:"user_avatar"`
	LikesCount     int       `json:"likes_count"`
	LikedByMe      bool      `json:"liked_by_me"`
}

type CreateCommentRequest struct {
	Body     string `json:"body" binding:"required"`
	ParentID *int64 `json:"parent_id"`
}

type DeleteCommentResponse struct {
	OK bool `json:"ok"`
}

type PostLike struct {
	ID     int64 `json:"id"`
	PostID int64 `json:"post_id"`
	UserID int64 `json:"user_id"`
}

type CommentLike struct {
	ID        int64 `json:"id"`
	CommentID int64 `json:"comment_id"`
	UserID    int64 `json:"user_id"`
}

type LikeToggleResponse struct {
	Liked      bool  `json:"liked"`
	LikesCount int64 `json:"likes_count"`
}

type Notification struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"user_id"`
	Type      string    `json:"type"`
	Message   string    `json:"message"`
	IsRead    bool      `json:"is_read"`
	CreatedAt time.Time `json:"created_at"`
}

type NotificationResponse struct {
	OK bool `json:"ok"`
}

type PostView struct {
	ID        int64     `json:"id"`
	PostID    int64     `json:"post_id"`
	UserID    int64     `json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
}

type ViewResponse struct {
	OK bool `json:"ok"`
}
