package handlers

import (
	"content/models"
	"content/websocket"
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// togglePostLike переключает лайк публикации.
func togglePostLike(
	ctx context.Context,
	db *pgxpool.Pool,
	postID int64,
	userID int64,
) (*models.LikeToggleResponse, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var lockedUserID int64

	err = tx.QueryRow(
		ctx,
		`SELECT id FROM users WHERE id = $1 FOR UPDATE`,
		userID,
	).Scan(&lockedUserID)
	if err != nil {
		return nil, err
	}

	var likeID int64

	err = tx.QueryRow(
		ctx,
		`SELECT id
		 FROM likes_posts
		 WHERE post_id = $1 AND user_id = $2`,
		postID,
		userID,
	).Scan(&likeID)

	var liked bool

	switch {
	case err == nil:
		_, err = tx.Exec(
			ctx,
			`DELETE FROM likes_posts
			 WHERE post_id = $1 AND user_id = $2`,
			postID,
			userID,
		)
		if err != nil {
			return nil, err
		}
		liked = false

	case errors.Is(err, pgx.ErrNoRows):
		_, err = tx.Exec(
			ctx,
			`INSERT INTO likes_posts (post_id, user_id)
			 VALUES ($1, $2)`,
			postID,
			userID,
		)
		if err != nil {
			return nil, err
		}
		liked = true

	default:
		return nil, err
	}

	var likesCount int64

	err = tx.QueryRow(
		ctx,
		`SELECT COUNT(*)
		 FROM likes_posts
		 WHERE post_id = $1`,
		postID,
	).Scan(&likesCount)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return &models.LikeToggleResponse{
		Liked:      liked,
		LikesCount: likesCount,
	}, nil
}

func toggleCommentLike(
	ctx context.Context,
	db *pgxpool.Pool,
	commentID int64,
	userID int64,
) (*models.LikeToggleResponse, int64, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback(ctx)

	var lockedUserID int64

	err = tx.QueryRow(
		ctx,
		`SELECT id FROM users WHERE id = $1 FOR UPDATE`,
		userID,
	).Scan(&lockedUserID)
	if err != nil {
		return nil, 0, err
	}

	var postID int64

	err = tx.QueryRow(
		ctx,
		`SELECT post_id
		 FROM comments
		 WHERE id = $1`,
		commentID,
	).Scan(&postID)

	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, err
	}
	if err != nil {
		return nil, 0, err
	}

	var likeID int64

	err = tx.QueryRow(
		ctx,
		`SELECT id
		 FROM likes_comments
		 WHERE comment_id = $1 AND user_id = $2`,
		commentID,
		userID,
	).Scan(&likeID)

	var liked bool

	switch {
	case err == nil:
		_, err = tx.Exec(
			ctx,
			`DELETE FROM likes_comments
			 WHERE comment_id = $1 AND user_id = $2`,
			commentID,
			userID,
		)
		if err != nil {
			return nil, 0, err
		}
		liked = false

	case errors.Is(err, pgx.ErrNoRows):
		_, err = tx.Exec(
			ctx,
			`INSERT INTO likes_comments (comment_id, user_id)
			 VALUES ($1, $2)`,
			commentID,
			userID,
		)
		if err != nil {
			return nil, 0, err
		}
		liked = true

	default:
		return nil, 0, err
	}

	var likesCount int64

	err = tx.QueryRow(
		ctx,
		`SELECT COUNT(*)
		 FROM likes_comments
		 WHERE comment_id = $1`,
		commentID,
	).Scan(&likesCount)
	if err != nil {
		return nil, 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, 0, err
	}

	return &models.LikeToggleResponse{
		Liked:      liked,
		LikesCount: likesCount,
	}, postID, nil
}

func TogglePostLike(db *pgxpool.Pool, hub *websocket.Hub) gin.HandlerFunc {
	return func(c *gin.Context) {
		postID, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Некорректный ID публикации",
			})
			return
		}

		userID := int64(getViewerID(c))
		if userID == 0 {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Необходима авторизация",
			})
			return
		}

		result, err := togglePostLike(
			c.Request.Context(),
			db,
			postID,
			userID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		if hub != nil {
			hub.Broadcast(postID, gin.H{
				"type":        "like",
				"post_id":     postID,
				"likes_count": result.LikesCount,
			})
		}

		c.JSON(http.StatusOK, result)
	}
}

func ToggleCommentLike(db *pgxpool.Pool, hub *websocket.Hub) gin.HandlerFunc {
	return func(c *gin.Context) {
		commentID, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Некорректный ID комментария",
			})
			return
		}

		userID := int64(getViewerID(c))
		if userID == 0 {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Необходима авторизация",
			})
			return
		}

		result, postID, err := toggleCommentLike(
			c.Request.Context(),
			db,
			commentID,
			userID,
		)

		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{
				"error": "Комментарий не найден",
			})
			return
		}

		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		if hub != nil {
			hub.Broadcast(postID, gin.H{
				"type":        "comment_like",
				"comment_id":  commentID,
				"likes_count": result.LikesCount,
			})
		}

		c.JSON(http.StatusOK, result)
	}
}
