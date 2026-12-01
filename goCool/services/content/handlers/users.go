package handlers

import (
	"content/models"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type activityDay struct {
	Day time.Time `json:"day"`
	Cnt int       `json:"cnt"`
}

type viewedPost struct {
	models.Post
	ViewedAt time.Time `json:"viewed_at"`
}

func queryActivityDays(
	c *gin.Context,
	db *pgxpool.Pool,
	query string,
	userID int,
) ([]activityDay, error) {
	rows, err := db.Query(c.Request.Context(), query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	days := make([]activityDay, 0)

	for rows.Next() {
		var day activityDay

		if err := rows.Scan(&day.Day, &day.Cnt); err != nil {
			return nil, err
		}

		days = append(days, day)
	}

	return days, rows.Err()
}

func GetUsers(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		viewerID := getViewerID(c)

		rows, err := db.Query(
			c.Request.Context(),
			`SELECT id, nick, role, avatar_url
			 FROM users
			 WHERE role != $1
			 ORDER BY created_at ASC`,
			"admin",
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		defer rows.Close()

		users := make([]map[string]interface{}, 0)

		for rows.Next() {
			var (
				id        int
				nick      string
				role      string
				avatarURL *string
			)

			if err := rows.Scan(&id, &nick, &role, &avatarURL); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}

			users = append(users, map[string]interface{}{
				"id":           id,
				"nick":         nick,
				"role":         role,
				"avatar_url":   avatarURL,
				"is_following": false,
			})
		}

		if err := rows.Err(); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		if viewerID > 0 && len(users) > 0 {
			subRows, err := db.Query(
				c.Request.Context(),
				`SELECT followee_id FROM subscriptions WHERE follower_id = $1`,
				viewerID,
			)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}

			followingSet := make(map[int]bool)

			for subRows.Next() {
				var followeeID int
				if err := subRows.Scan(&followeeID); err != nil {
					subRows.Close()
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
				followingSet[followeeID] = true
			}

			if err := subRows.Err(); err != nil {
				subRows.Close()
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			subRows.Close()

			for _, user := range users {
				id := user["id"].(int)
				user["is_following"] = followingSet[id]
			}
		}

		c.JSON(http.StatusOK, users)
	}
}

func GetUserActivity(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Некорректный ID пользователя"})
			return
		}

		posts, err := queryActivityDays(
			c,
			db,
			`SELECT DATE(created_at) AS day, COUNT(*)::int AS cnt
			 FROM posts
			 WHERE user_id = $1 AND deleted = FALSE AND created_at > NOW() - INTERVAL '30 days'
			 GROUP BY DATE(created_at)
			 ORDER BY day`,
			userID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		comments, err := queryActivityDays(
			c,
			db,
			`SELECT DATE(created_at) AS day, COUNT(*)::int AS cnt
			 FROM comments
			 WHERE user_id = $1 AND deleted = FALSE AND created_at > NOW() - INTERVAL '30 days'
			 GROUP BY DATE(created_at)
			 ORDER BY day`,
			userID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		likes, err := queryActivityDays(
			c,
			db,
			`SELECT DATE(lp.created_at) AS day, COUNT(*)::int AS cnt
			 FROM likes_posts lp
			 JOIN posts p ON lp.post_id = p.id
			 WHERE p.user_id = $1 AND lp.created_at > NOW() - INTERVAL '30 days'
			 GROUP BY DATE(lp.created_at)
			 ORDER BY day`,
			userID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		views, err := queryActivityDays(
			c,
			db,
			`SELECT DATE(pv.viewed_at) AS day, COUNT(*)::int AS cnt
			 FROM post_views pv
			 JOIN posts p ON pv.post_id = p.id
			 WHERE p.user_id = $1 AND pv.viewed_at > NOW() - INTERVAL '30 days'
			 GROUP BY DATE(pv.viewed_at)
			 ORDER BY day`,
			userID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"posts":    posts,
			"comments": comments,
			"likes":    likes,
			"views":    views,
		})
	}
}

func GetUserComments(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Некорректный ID пользователя"})
			return
		}

		rows, err := db.Query(
			c.Request.Context(),
			`SELECT to_jsonb(c) || jsonb_build_object('post_body', p.body)
			 FROM comments c
			 JOIN posts p ON c.post_id = p.id
			 WHERE c.user_id = $1 AND c.deleted = FALSE
			 ORDER BY c.created_at DESC`,
			userID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		defer rows.Close()

		comments := make([]map[string]interface{}, 0)

		for rows.Next() {
			var raw []byte

			if err := rows.Scan(&raw); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}

			var comment map[string]interface{}
			if err := json.Unmarshal(raw, &comment); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}

			comments = append(comments, comment)
		}

		if err := rows.Err(); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, comments)
	}
}

func GetUserPosts(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Некорректный ID пользователя"})
			return
		}

		viewerID := getViewerID(c)

		rows, err := db.Query(
			c.Request.Context(),
			`SELECT
				p.id,
				p.user_id,
				p.body,
				p.created_at,
				p.deleted,
				p.deleted_by_admin,
				u.nick AS username,
				u.avatar_url AS user_avatar
			 FROM posts p
			 JOIN users u ON p.user_id = u.id
			 WHERE p.user_id = $1 AND p.deleted = FALSE
			 ORDER BY p.created_at DESC`,
			userID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		defer rows.Close()

		posts := make([]models.Post, 0)

		for rows.Next() {
			var post models.Post

			if err := rows.Scan(
				&post.ID,
				&post.UserID,
				&post.Body,
				&post.CreatedAt,
				&post.Deleted,
				&post.DeletedByAdmin,
				&post.Username,
				&post.UserAvatar,
			); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}

			posts = append(posts, post)
		}

		if err := rows.Err(); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		if err := enrichPosts(c.Request.Context(), db, posts, viewerID); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, posts)
	}
}

func GetUserProfile(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Некорректный ID пользователя"})
			return
		}

		viewerID := getViewerID(c)

		var (
			id        int
			nick      string
			email     string
			role      string
			avatarURL *string
			createdAt time.Time
			banned    bool
			bannedAt  *time.Time
		)

		err = db.QueryRow(
			c.Request.Context(),
			`SELECT id, nick, email, role, avatar_url, created_at, banned, banned_at
			 FROM users
			 WHERE id = $1`,
			userID,
		).Scan(
			&id,
			&nick,
			&email,
			&role,
			&avatarURL,
			&createdAt,
			&banned,
			&bannedAt,
		)

		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Пользователь не найден"})
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		var (
			postsCount            int64
			commentsCount         int64
			receivedPostLikes     int64
			receivedCommentLikes  int64
			receivedViews         int64
			followersCount        int64
			followingCount        int64
		)

		err = db.QueryRow(
			c.Request.Context(),
			`SELECT
				(SELECT COUNT(*) FROM posts WHERE user_id = $1 AND deleted = FALSE),
				(SELECT COUNT(*) FROM comments WHERE user_id = $1 AND deleted = FALSE),
				(SELECT COUNT(*) FROM likes_posts lp JOIN posts p ON lp.post_id = p.id WHERE p.user_id = $1),
				(SELECT COUNT(*) FROM likes_comments lc JOIN comments c ON lc.comment_id = c.id WHERE c.user_id = $1),
				(SELECT COUNT(*) FROM post_views pv JOIN posts p ON pv.post_id = p.id WHERE p.user_id = $1),
				(SELECT COUNT(*) FROM subscriptions WHERE followee_id = $1),
				(SELECT COUNT(*) FROM subscriptions WHERE follower_id = $1)`,
			userID,
		).Scan(
			&postsCount,
			&commentsCount,
			&receivedPostLikes,
			&receivedCommentLikes,
			&receivedViews,
			&followersCount,
			&followingCount,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		isFollowing := false
		if viewerID > 0 && viewerID != userID {
			var subID int
			err = db.QueryRow(
				c.Request.Context(),
				`SELECT id FROM subscriptions
				 WHERE follower_id = $1 AND followee_id = $2`,
				viewerID,
				userID,
			).Scan(&subID)
			if err == nil {
				isFollowing = true
			} else if !errors.Is(err, pgx.ErrNoRows) {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
		}

		c.JSON(http.StatusOK, gin.H{
			"id":                     id,
			"nick":                   nick,
			"email":                  email,
			"role":                   role,
			"avatar_url":             avatarURL,
			"created_at":             createdAt,
			"banned":                 banned,
			"banned_at":              bannedAt,
			"posts_count":            postsCount,
			"comments_count":         commentsCount,
			"received_post_likes":    receivedPostLikes,
			"received_comment_likes": receivedCommentLikes,
			"received_views":         receivedViews,
			"followers_count":        followersCount,
			"following_count":        followingCount,
			"is_following":           isFollowing,
		})
	}
}

func UpdateUserProfile(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := getViewerID(c)
		if userID <= 0 {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Необходима авторизация"})
			return
		}

		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxRequestSize)

		if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
			var maxBytesError *http.MaxBytesError
			if errors.As(err, &maxBytesError) {
				c.JSON(http.StatusRequestEntityTooLarge, gin.H{
					"error": "Файл слишком большой. Максимальный размер — 300 МБ.",
				})
				return
			}

			c.JSON(http.StatusBadRequest, gin.H{"error": "Некорректное тело запроса"})
			return
		}

		if c.Request.MultipartForm != nil {
			defer c.Request.MultipartForm.RemoveAll()
		}

		nick := strings.TrimSpace(c.Request.FormValue("nick"))
		email := strings.TrimSpace(strings.ToLower(c.Request.FormValue("email")))

		var avatarURL *string

		fileHeader, err := c.FormFile("avatar")
		if err == nil && fileHeader != nil {
			uploadsDir, dirErr := getUploadsDir()
			if dirErr != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": dirErr.Error()})
				return
			}

			filename, _, _, _, _, saveErr := saveUploadedFile(fileHeader, uploadsDir)
			if saveErr != nil {
				if strings.Contains(saveErr.Error(), "Файл слишком большой") {
					c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": saveErr.Error()})
					return
				}
				c.JSON(http.StatusInternalServerError, gin.H{"error": saveErr.Error()})
				return
			}

			url := "/uploads/" + filename
			avatarURL = &url
		} else if err != nil && !errors.Is(err, http.ErrMissingFile) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Некорректный файл аватара"})
			return
		}

		fields := make([]string, 0, 3)
		vals := make([]any, 0, 4)

		if nick != "" {
			vals = append(vals, nick)
			fields = append(fields, "nick = $"+strconv.Itoa(len(vals)))
		}
		if email != "" {
			vals = append(vals, email)
			fields = append(fields, "email = $"+strconv.Itoa(len(vals)))
		}
		if avatarURL != nil {
			vals = append(vals, *avatarURL)
			fields = append(fields, "avatar_url = $"+strconv.Itoa(len(vals)))
		}

		if len(fields) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Нечего обновлять"})
			return
		}

		vals = append(vals, userID)
		query := `UPDATE users SET ` + strings.Join(fields, ", ") +
			` WHERE id = $` + strconv.Itoa(len(vals)) +
			` RETURNING id, nick, email, role, avatar_url, created_at`

		var (
			id            int
			updatedNick   string
			updatedEmail  string
			role          string
			updatedAvatar *string
			createdAt     time.Time
		)

		err = db.QueryRow(c.Request.Context(), query, vals...).Scan(
			&id,
			&updatedNick,
			&updatedEmail,
			&role,
			&updatedAvatar,
			&createdAt,
		)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				if strings.Contains(pgErr.Detail, "nick") {
					c.JSON(http.StatusConflict, gin.H{
						"error": "Этот никнейм уже занят. Выберите другой.",
					})
					return
				}
				if strings.Contains(pgErr.Detail, "email") {
					c.JSON(http.StatusConflict, gin.H{
						"error": "Этот email уже используется.",
					})
					return
				}
				c.JSON(http.StatusConflict, gin.H{"error": "Такие данные уже заняты."})
				return
			}

			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"id":         id,
			"nick":       updatedNick,
			"email":      updatedEmail,
			"role":       role,
			"avatar_url": updatedAvatar,
			"created_at": createdAt,
		})
	}
}

func GetUserViews(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Некорректный ID пользователя"})
			return
		}

		requesterID := getViewerID(c)
		requesterRole := c.GetString("role")

		if requesterID != userID && requesterRole != "admin" {
			c.JSON(http.StatusForbidden, gin.H{"error": "Нет доступа"})
			return
		}

		rows, err := db.Query(
			c.Request.Context(),
			`SELECT
				pv.viewed_at,
				p.id,
				p.user_id,
				p.body,
				p.created_at,
				p.deleted,
				p.deleted_by_admin,
				u.nick AS username,
				u.avatar_url AS user_avatar
			 FROM post_views pv
			 JOIN posts p ON pv.post_id = p.id
			 JOIN users u ON p.user_id = u.id
			 WHERE pv.user_id = $1 AND p.deleted = FALSE
			 ORDER BY pv.viewed_at DESC`,
			userID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		defer rows.Close()

		posts := make([]models.Post, 0)
		viewedAts := make([]time.Time, 0)

		for rows.Next() {
			var (
				viewedAt time.Time
				post     models.Post
			)

			if err := rows.Scan(
				&viewedAt,
				&post.ID,
				&post.UserID,
				&post.Body,
				&post.CreatedAt,
				&post.Deleted,
				&post.DeletedByAdmin,
				&post.Username,
				&post.UserAvatar,
			); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}

			posts = append(posts, post)
			viewedAts = append(viewedAts, viewedAt)
		}

		if err := rows.Err(); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		if err := enrichPosts(c.Request.Context(), db, posts, requesterID); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		result := make([]viewedPost, 0, len(posts))
		for i := range posts {
			result = append(result, viewedPost{
				Post:     posts[i],
				ViewedAt: viewedAts[i],
			})
		}

		c.JSON(http.StatusOK, result)
	}
}

func loadFollowRelations(
	c *gin.Context,
	db *pgxpool.Pool,
	query string,
	userID int,
) ([]map[string]interface{}, error) {
	rows, err := db.Query(c.Request.Context(), query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	users := make([]map[string]interface{}, 0)
	ids := make([]int, 0)

	for rows.Next() {
		var (
			id        int
			nick      string
			avatarURL *string
			createdAt time.Time
		)

		if err := rows.Scan(&id, &nick, &avatarURL, &createdAt); err != nil {
			return nil, err
		}

		ids = append(ids, id)
		users = append(users, map[string]interface{}{
			"id":           id,
			"nick":         nick,
			"avatar_url":   avatarURL,
			"created_at":   createdAt,
			"is_following": false,
		})
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	viewerID := getViewerID(c)
	if viewerID > 0 && len(ids) > 0 {
		subRows, err := db.Query(
			c.Request.Context(),
			`SELECT followee_id
			 FROM subscriptions
			 WHERE follower_id = $1 AND followee_id = ANY($2)`,
			viewerID,
			ids,
		)
		if err != nil {
			return nil, err
		}

		followingSet := make(map[int]bool)
		for subRows.Next() {
			var followeeID int
			if err := subRows.Scan(&followeeID); err != nil {
				subRows.Close()
				return nil, err
			}
			followingSet[followeeID] = true
		}
		if err := subRows.Err(); err != nil {
			subRows.Close()
			return nil, err
		}
		subRows.Close()

		for _, user := range users {
			id := user["id"].(int)
			user["is_following"] = followingSet[id]
		}
	}

	return users, nil
}

func GetUserFollowers(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Некорректный ID пользователя"})
			return
		}

		followers, err := loadFollowRelations(
			c,
			db,
			`SELECT u.id, u.nick, u.avatar_url, u.created_at
			 FROM users u
			 JOIN subscriptions s ON u.id = s.follower_id
			 WHERE s.followee_id = $1
			 ORDER BY s.created_at DESC`,
			userID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, followers)
	}
}

func GetUserFollowing(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Некорректный ID пользователя"})
			return
		}

		following, err := loadFollowRelations(
			c,
			db,
			`SELECT u.id, u.nick, u.avatar_url, u.created_at
			 FROM users u
			 JOIN subscriptions s ON u.id = s.followee_id
			 WHERE s.follower_id = $1
			 ORDER BY s.created_at DESC`,
			userID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, following)
	}
}

func ToggleSubscription(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		followeeID, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Некорректный ID пользователя"})
			return
		}

		followerID := getViewerID(c)
		if followerID <= 0 {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Необходима авторизация"})
			return
		}

		if followeeID == followerID {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Нельзя подписаться на себя"})
			return
		}

		var subID int
		err = db.QueryRow(
			c.Request.Context(),
			`SELECT id FROM subscriptions
			 WHERE follower_id = $1 AND followee_id = $2`,
			followerID,
			followeeID,
		).Scan(&subID)

		if err == nil {
			_, err = db.Exec(
				c.Request.Context(),
				`DELETE FROM subscriptions
				 WHERE follower_id = $1 AND followee_id = $2`,
				followerID,
				followeeID,
			)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			c.JSON(http.StatusOK, gin.H{"subscribed": false})
			return
		}

		if !errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		_, err = db.Exec(
			c.Request.Context(),
			`INSERT INTO subscriptions (follower_id, followee_id)
			 VALUES ($1, $2)`,
			followerID,
			followeeID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, gin.H{"subscribed": true})
	}
}

func ToggleBan(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		targetID, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Некорректный ID пользователя"})
			return
		}

		adminID := getViewerID(c)
		if adminID <= 0 {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Необходима авторизация"})
			return
		}

		var role string
		err = db.QueryRow(
			c.Request.Context(),
			`SELECT role FROM users WHERE id = $1`,
			adminID,
		).Scan(&role)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		if role != "admin" {
			c.JSON(http.StatusForbidden, gin.H{"error": "Только администраторы могут банить"})
			return
		}

		if targetID == adminID {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Нельзя банить себя"})
			return
		}

		var (
			isBanned bool
			nick     string
		)

		err = db.QueryRow(
			c.Request.Context(),
			`SELECT banned, nick FROM users WHERE id = $1`,
			targetID,
		).Scan(&isBanned, &nick)

		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Пользователь не найден"})
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		newBanned := !isBanned
		var bannedAt *time.Time
		if newBanned {
			now := time.Now()
			bannedAt = &now
		}

		_, err = db.Exec(
			c.Request.Context(),
			`UPDATE users SET banned = $1, banned_at = $2 WHERE id = $3`,
			newBanned,
			bannedAt,
			targetID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		notifType := "user_unbanned"
		message := "Ваш аккаунт был разблокирован. Вы снова можете публиковать посты и комментарии."
		if newBanned {
			notifType = "user_banned"
			message = "Ваш аккаунт был заблокирован администратором. Вы не можете публиковать посты и комментарии."
		}

		_, err = db.Exec(
			c.Request.Context(),
			`INSERT INTO notifications (user_id, type, message)
			 VALUES ($1, $2, $3)`,
			targetID,
			notifType,
			message,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		responseMessage := "Пользователь разблокирован"
		if newBanned {
			responseMessage = "Пользователь заблокирован"
		}

		c.JSON(http.StatusOK, gin.H{
			"banned":  newBanned,
			"message": responseMessage,
		})
	}
}

func GetLikedPosts(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := getViewerID(c)
		if userID <= 0 {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Необходима авторизация"})
			return
		}

		rows, err := db.Query(
			c.Request.Context(),
			`SELECT
				p.id,
				p.user_id,
				p.body,
				p.created_at,
				p.deleted,
				p.deleted_by_admin,
				u.nick AS username,
				u.avatar_url AS user_avatar
			 FROM likes_posts lp
			 JOIN posts p ON lp.post_id = p.id
			 JOIN users u ON p.user_id = u.id
			 WHERE lp.user_id = $1 AND p.deleted = FALSE
			 ORDER BY lp.created_at DESC`,
			userID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		defer rows.Close()

		posts := make([]models.Post, 0)

		for rows.Next() {
			var post models.Post

			if err := rows.Scan(
				&post.ID,
				&post.UserID,
				&post.Body,
				&post.CreatedAt,
				&post.Deleted,
				&post.DeletedByAdmin,
				&post.Username,
				&post.UserAvatar,
			); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}

			posts = append(posts, post)
		}

		if err := rows.Err(); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		if err := enrichPosts(c.Request.Context(), db, posts, userID); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, posts)
	}
}
