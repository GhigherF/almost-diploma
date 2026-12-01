package handlers

import (
	"content/websocket"
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
)

type CreateCommentRequest struct {
	Body     string `json:"body"`
	ParentID *int64 `json:"parent_id"`
}

func validateComment(body string) string {
	if strings.TrimSpace(body) == "" {
		return "Комментарий не может быть пустым"
	}

	if len(utf16.Encode([]rune(body))) > 5000 {
		return "Комментарий не может превышать 5000 символов"
	}

	return ""
}

func getCommentsCount(db *pgxpool.Pool, postID int64) (int, error) {
	var count int

	err := db.QueryRow(
		context.Background(),
		`SELECT COUNT(*)::int
		 FROM comments
		 WHERE post_id = $1 AND deleted = FALSE`,
		postID,
	).Scan(&count)

	return count, err
}

func getCommentViewerID(c *gin.Context) int64 {
	userID := c.GetInt("user_id")

	if userID != 0 {
		return int64(userID)
	}

	return int64(getViewerID(c))
}

func commentLikesCount(comment map[string]interface{}) int {
	switch value := comment["likes_count"].(type) {
	case float64:
		return int(value)
	case int:
		return value
	case int64:
		return int(value)
	default:
		return 0
	}
}

func GetComments(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		postID, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Некорректный ID поста",
			})
			return
		}

		viewerID := getCommentViewerID(c)

		rows, err := db.Query(
			c.Request.Context(),
			`SELECT
				to_jsonb(cm) || jsonb_build_object(
					'username', u.nick,
					'user_avatar', u.avatar_url,
					'likes_count', (
						SELECT COUNT(*)::int
						FROM likes_comments lc
						WHERE lc.comment_id = cm.id
					),
					'liked_by_me', CASE
						WHEN $2 = 0 THEN FALSE
						ELSE EXISTS (
							SELECT 1
							FROM likes_comments ml
							WHERE ml.comment_id = cm.id
							  AND ml.user_id = $2
						)
					END
				)
			FROM comments cm
			JOIN users u ON u.id = cm.user_id
			WHERE cm.post_id = $1
			ORDER BY cm.created_at ASC`,
			postID,
			viewerID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}
		defer rows.Close()

		comments := make([]map[string]interface{}, 0)

		for rows.Next() {
			var raw []byte

			if err := rows.Scan(&raw); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{
					"error": err.Error(),
				})
				return
			}

			var comment map[string]interface{}

			if err := json.Unmarshal(raw, &comment); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{
					"error": err.Error(),
				})
				return
			}

			comments = append(comments, comment)
		}

		if err := rows.Err(); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		// Сохраняем исходный порядок комментариев,
		// но сортируем ответы одного родительского комментария по лайкам.
		sort.SliceStable(comments, func(i, j int) bool {
			parentI := comments[i]["parent_id"]
			parentJ := comments[j]["parent_id"]

			if reflect.DeepEqual(parentI, parentJ) {
				return commentLikesCount(comments[i]) >
					commentLikesCount(comments[j])
			}

			return false
		})

		c.JSON(http.StatusOK, comments)
	}
}

func CreateComment(db *pgxpool.Pool, hub *websocket.Hub) gin.HandlerFunc {
	return func(c *gin.Context) {
		postID, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Некорректный ID поста",
			})
			return
		}

		var request CreateCommentRequest

		if err := c.ShouldBindJSON(&request); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Некорректное тело запроса",
			})
			return
		}

		if request.Body == "" {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "body обязателен",
			})
			return
		}

		if message := validateComment(request.Body); message != "" {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": message,
			})
			return
		}

		userID := getCommentViewerID(c)

		if userID == 0 {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Необходима авторизация",
			})
			return
		}

		var banned bool

		err = db.QueryRow(
			c.Request.Context(),
			`SELECT banned FROM users WHERE id = $1`,
			userID,
		).Scan(&banned)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		if banned {
			c.JSON(http.StatusForbidden, gin.H{
				"error": "Ваш аккаунт заблокирован. Вы не можете оставлять комментарии.",
			})
			return
		}

		var raw []byte

		err = db.QueryRow(
			c.Request.Context(),
			`INSERT INTO comments (
				post_id,
				user_id,
				body,
				parent_id
			)
			VALUES ($1, $2, $3, $4)
			RETURNING to_jsonb(comments)`,
			postID,
			userID,
			request.Body,
			request.ParentID,
		).Scan(&raw)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		var comment map[string]interface{}

		if err := json.Unmarshal(raw, &comment); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		var username string
		var userAvatar *string

		err = db.QueryRow(
			c.Request.Context(),
			`SELECT nick, avatar_url
			 FROM users
			 WHERE id = $1`,
			userID,
		).Scan(&username, &userAvatar)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		comment["username"] = username
		comment["user_avatar"] = userAvatar
		comment["likes_count"] = 0
		comment["liked_by_me"] = false

		commentsCount, err := getCommentsCount(db, postID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		if hub != nil {
			hub.Broadcast(postID, gin.H{
				"type":           "comment",
				"comment":        comment,
				"comments_count": commentsCount,
			})
		}

		c.JSON(http.StatusCreated, comment)
	}
}

func truncateCommentBody(body string, limit int) string {
	runes := []rune(body)
	encoded := utf16.Encode(runes)

	if len(encoded) <= limit {
		return body
	}

	encoded = encoded[:limit]

	// Не оставляем одиночный старший суррогат.
	if len(encoded) > 0 &&
		encoded[len(encoded)-1] >= 0xD800 &&
		encoded[len(encoded)-1] <= 0xDBFF {
		encoded = encoded[:len(encoded)-1]
	}

	return string(utf16.Decode(encoded))
}

func DeleteComment(db *pgxpool.Pool, hub *websocket.Hub) gin.HandlerFunc {
	return func(c *gin.Context) {
		commentID, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Некорректный ID комментария",
			})
			return
		}

		userID := getCommentViewerID(c)
		userRole := c.GetString("role")

		var postID int64
		var commentUserID int64
		var body string

		err = db.QueryRow(
			c.Request.Context(),
			`SELECT post_id, user_id, body
			 FROM comments
			 WHERE id = $1`,
			commentID,
		).Scan(&postID, &commentUserID, &body)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{
				"error": "Комментарий не найден",
			})
			return
		}

		deletedByAdmin := false

		if userRole == "admin" && commentUserID != userID {
			_, err = db.Exec(
				c.Request.Context(),
				`UPDATE comments
				 SET deleted = TRUE,
				     deleted_by_admin = TRUE
				 WHERE id = $1`,
				commentID,
			)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{
					"error": err.Error(),
				})
				return
			}

			deletedByAdmin = true

			message := "Ваш комментарий «" +
				truncateCommentBody(body, 60)

			if len(utf16.Encode([]rune(body))) > 60 {
				message += "..."
			}

			message += "» был удалён администратором."

			_, err = db.Exec(
				c.Request.Context(),
				`INSERT INTO notifications (
					user_id,
					type,
					message
				)
				VALUES ($1, 'comment_deleted_by_admin', $2)`,
				commentUserID,
				message,
			)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{
					"error": err.Error(),
				})
				return
			}
		} else if commentUserID == userID {
			_, err = db.Exec(
				c.Request.Context(),
				`UPDATE comments
				 SET deleted = TRUE
				 WHERE id = $1`,
				commentID,
			)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{
					"error": err.Error(),
				})
				return
			}
		} else {
			c.JSON(http.StatusForbidden, gin.H{
				"error": "Нет доступа",
			})
			return
		}

		commentsCount, err := getCommentsCount(db, postID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		if hub != nil {
			hub.Broadcast(postID, gin.H{
				"type":              "comment_deleted",
				"comment_id":        commentID,
				"deleted_by_admin":  deletedByAdmin,
				"comments_count":    commentsCount,
			})
		}

		c.JSON(http.StatusOK, gin.H{
			"ok": true,
		})
	}
}
