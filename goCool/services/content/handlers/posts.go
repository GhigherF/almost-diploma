package handlers

import (
	"content/models"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	maxPostFileSize int64 = 300 << 20
	maxPostFiles          = 20
	maxRequestSize  int64 = maxPostFiles*maxPostFileSize + 32<<20
)

type CreatePostRequest struct {
	Body string `json:"body"`
}

type CreatedPost struct {
	ID             int               `json:"id"`
	UserID         int               `json:"user_id"`
	Body           string            `json:"body"`
	CreatedAt      time.Time         `json:"created_at"`
	Deleted        bool              `json:"deleted"`
	DeletedByAdmin bool              `json:"deleted_by_admin"`
	Files          []models.PostFile `json:"files"`
}

func getViewerID(c *gin.Context) int {
	value, exists := c.Get("user_id")
	if !exists {
		return 0
	}

	switch id := value.(type) {
	case int:
		return id
	case int32:
		return int(id)
	case int64:
		return int(id)
	case float64:
		return int(id)
	default:
		return 0
	}
}

func generateUUID() (string, error) {
	var uuid [16]byte

	if _, err := rand.Read(uuid[:]); err != nil {
		return "", err
	}

	uuid[6] = (uuid[6] & 0x0f) | 0x40
	uuid[8] = (uuid[8] & 0x3f) | 0x80

	encoded := hex.EncodeToString(uuid[:])

	return fmt.Sprintf(
		"%s-%s-%s-%s-%s",
		encoded[0:8],
		encoded[8:12],
		encoded[12:16],
		encoded[16:20],
		encoded[20:32],
	), nil
}

func decodeUploadOriginalName(name string) string {
	if name == "" {
		return "file"
	}

	if !strings.ContainsAny(name, "ÃÐÑÂ") {
		return name
	}

	latin1Bytes := make([]byte, 0, len(name))

	for _, r := range name {
		if r > 255 {
			return name
		}

		latin1Bytes = append(latin1Bytes, byte(r))
	}

	decoded := string(latin1Bytes)

	if !utf8.ValidString(decoded) {
		return name
	}

	return decoded
}

func resolveFileType(mimeType string) string {
	switch {
	case mimeType == "image/gif":
		return "gif"
	case strings.HasPrefix(mimeType, "image/"):
		return "image"
	case strings.HasPrefix(mimeType, "video/"):
		return "video"
	case strings.HasPrefix(mimeType, "audio/"):
		return "audio"
	case strings.HasPrefix(mimeType, "application/"):
		return "document"
	default:
		return "other"
	}
}

func getUploadsDir() (string, error) {
	uploadsDir, err := filepath.Abs("uploads")
	if err != nil {
		return "", err
	}

	if err := os.MkdirAll(uploadsDir, 0755); err != nil {
		return "", err
	}

	return uploadsDir, nil
}

func saveUploadedFile(
	header *multipart.FileHeader,
	uploadsDir string,
) (
	filename string,
	originalName string,
	mimeType string,
	size int64,
	fullPath string,
	err error,
) {
	if header.Size > maxPostFileSize {
		err = fmt.Errorf(
			"Файл слишком большой. Максимальный размер — 300 МБ.",
		)
		return
	}

	src, err := header.Open()
	if err != nil {
		return
	}
	defer src.Close()

	originalName = decodeUploadOriginalName(header.Filename)

	if originalName == "" {
		originalName = "file"
	}

	normalizedName := strings.ReplaceAll(originalName, "\\", "/")
	extension := filepath.Ext(filepath.Base(normalizedName))

	uuid, err := generateUUID()
	if err != nil {
		return
	}

	filename = uuid + extension
	fullPath = filepath.Join(uploadsDir, filename)

	mimeType = header.Header.Get("Content-Type")

	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	dst, err := os.OpenFile(
		fullPath,
		os.O_WRONLY|os.O_CREATE|os.O_EXCL,
		0644,
	)
	if err != nil {
		return
	}

	written, copyErr := io.Copy(
		dst,
		io.LimitReader(src, maxPostFileSize+1),
	)

	closeErr := dst.Close()

	if copyErr != nil {
		_ = os.Remove(fullPath)
		err = copyErr
		return
	}

	if closeErr != nil {
		_ = os.Remove(fullPath)
		err = closeErr
		return
	}

	if written > maxPostFileSize {
		_ = os.Remove(fullPath)
		err = fmt.Errorf(
			"Файл слишком большой. Максимальный размер — 300 МБ.",
		)
		return
	}

	size = written

	return
}

func enrichPosts(
	ctx context.Context,
	db *pgxpool.Pool,
	posts []models.Post,
	viewerID int,
) error {
	if len(posts) == 0 {
		return nil
	}

	postIDs := make([]int, 0, len(posts))
	postMap := make(map[int]int, len(posts))

	for i, post := range posts {
		postIDs = append(postIDs, post.ID)
		postMap[post.ID] = i

		posts[i].Files = []models.PostFile{}
		posts[i].LikesCount = 0
		posts[i].CommentsCount = 0
		posts[i].ViewsCount = 0
		posts[i].LikedByMe = false
	}

	filesRows, err := db.Query(ctx, `
		SELECT
			id,
			post_id,
			file_url,
			file_type,
			original_name,
			mime_type,
			size_bytes,
			created_at
		FROM post_files
		WHERE post_id = ANY($1)
		ORDER BY created_at ASC
	`, postIDs)
	if err != nil {
		return err
	}

	for filesRows.Next() {
		var file models.PostFile

		err := filesRows.Scan(
			&file.ID,
			&file.PostID,
			&file.FileURL,
			&file.FileType,
			&file.OriginalName,
			&file.MimeType,
			&file.SizeBytes,
			&file.CreatedAt,
		)
		if err != nil {
			filesRows.Close()
			return err
		}

		if index, exists := postMap[file.PostID]; exists {
			posts[index].Files = append(posts[index].Files, file)
		}
	}

	if err := filesRows.Err(); err != nil {
		filesRows.Close()
		return err
	}
	filesRows.Close()

	if err := loadPostCounts(
		ctx,
		db,
		postIDs,
		posts,
		"likes_posts",
		func(post *models.Post, count int) {
			post.LikesCount = count
		},
	); err != nil {
		return err
	}

	if err := loadPostCounts(
		ctx,
		db,
		postIDs,
		posts,
		"comments",
		func(post *models.Post, count int) {
			post.CommentsCount = count
		},
	); err != nil {
		return err
	}

	if err := loadPostCounts(
		ctx,
		db,
		postIDs,
		posts,
		"post_views",
		func(post *models.Post, count int) {
			post.ViewsCount = count
		},
	); err != nil {
		return err
	}

	if viewerID > 0 {
		rows, err := db.Query(ctx, `
			SELECT post_id
			FROM likes_posts
			WHERE user_id = $1
			  AND post_id = ANY($2)
		`, viewerID, postIDs)
		if err != nil {
			return err
		}

		for rows.Next() {
			var postID int

			if err := rows.Scan(&postID); err != nil {
				rows.Close()
				return err
			}

			if index, exists := postMap[postID]; exists {
				posts[index].LikedByMe = true
			}
		}

		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}

		rows.Close()
	}

	return nil
}

func loadPostCounts(
	ctx context.Context,
	db *pgxpool.Pool,
	postIDs []int,
	posts []models.Post,
	table string,
	setCount func(post *models.Post, count int),
) error {
	query := ""

	switch table {
	case "likes_posts":
		query = `
			SELECT post_id, COUNT(*) AS cnt
			FROM likes_posts
			WHERE post_id = ANY($1)
			GROUP BY post_id
		`

	case "comments":
		query = `
			SELECT post_id, COUNT(*) AS cnt
			FROM comments
			WHERE post_id = ANY($1)
			  AND deleted = FALSE
			GROUP BY post_id
		`

	case "post_views":
		query = `
			SELECT post_id, COUNT(*) AS cnt
			FROM post_views
			WHERE post_id = ANY($1)
			GROUP BY post_id
		`

	default:
		return fmt.Errorf("unknown post count table: %s", table)
	}

	rows, err := db.Query(ctx, query, postIDs)
	if err != nil {
		return err
	}
	defer rows.Close()

	postMap := make(map[int]int, len(posts))

	for i := range posts {
		postMap[posts[i].ID] = i
	}

	for rows.Next() {
		var postID int
		var count int

		if err := rows.Scan(&postID, &count); err != nil {
			return err
		}

		if index, exists := postMap[postID]; exists {
			setCount(&posts[index], count)
		}
	}

	return rows.Err()
}

func GetPosts(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()

		includeViewed := c.Query("includeViewed") == "true"

		limit, err := strconv.Atoi(c.DefaultQuery("limit", "20"))
		if err != nil || limit == 0 {
			limit = 20
		}

		offset, err := strconv.Atoi(c.DefaultQuery("offset", "0"))
		if err != nil || offset == 0 {
			offset = 0
		}

		viewerID := getViewerID(c)

		followedIDs := make(map[int]bool)

		if viewerID > 0 {
			rows, err := db.Query(ctx, `
				SELECT followee_id
				FROM subscriptions
				WHERE follower_id = $1
			`, viewerID)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{
					"error": err.Error(),
				})
				return
			}

			for rows.Next() {
				var followeeID int

				if err := rows.Scan(&followeeID); err != nil {
					rows.Close()
					c.JSON(http.StatusInternalServerError, gin.H{
						"error": err.Error(),
					})
					return
				}

				followedIDs[followeeID] = true
			}

			if err := rows.Err(); err != nil {
				rows.Close()
				c.JSON(http.StatusInternalServerError, gin.H{
					"error": err.Error(),
				})
				return
			}

			rows.Close()
		}

		query := `
			SELECT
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
			WHERE p.deleted = FALSE
		`

		args := make([]any, 0)

		if viewerID > 0 && !includeViewed {
			args = append(args, viewerID)

			query += fmt.Sprintf(
				" AND p.user_id != $%d",
				len(args),
			)

			args = append(args, viewerID)

			query += fmt.Sprintf(`
				AND p.id NOT IN (
					SELECT post_id
					FROM post_views
					WHERE user_id = $%d
				)
			`, len(args))
		}

		args = append(args, limit)
		limitParam := len(args)

		args = append(args, offset)
		offsetParam := len(args)

		query += fmt.Sprintf(
			" ORDER BY p.created_at DESC LIMIT $%d OFFSET $%d",
			limitParam,
			offsetParam,
		)

		rows, err := db.Query(ctx, query, args...)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}
		defer rows.Close()

		posts := make([]models.Post, 0)

		for rows.Next() {
			var post models.Post

			err := rows.Scan(
				&post.ID,
				&post.UserID,
				&post.Body,
				&post.CreatedAt,
				&post.Deleted,
				&post.DeletedByAdmin,
				&post.Username,
				&post.UserAvatar,
			)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{
					"error": err.Error(),
				})
				return
			}

			posts = append(posts, post)
		}

		if err := rows.Err(); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		if err := enrichPosts(ctx, db, posts, viewerID); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		sortByLikes := func(items []models.Post) {
			sort.Slice(items, func(i, j int) bool {
				return items[i].LikesCount > items[j].LikesCount
			})
		}

		followed := make([]models.Post, 0)
		others := make([]models.Post, 0)

		if len(followedIDs) > 0 && !includeViewed {
			for _, post := range posts {
				if followedIDs[post.UserID] {
					followed = append(followed, post)
				} else {
					others = append(others, post)
				}
			}

			sortByLikes(followed)
			sortByLikes(others)
		} else {
			others = posts
			sortByLikes(others)
		}

		c.JSON(http.StatusOK, gin.H{
			"followed": followed,
			"others":   others,
			"hasMore":  len(posts) == limit,
		})
	}
}

func GetPostById(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()

		postID, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Некорректный ID поста",
			})
			return
		}

		viewerID := getViewerID(c)

		var post models.Post

		err = db.QueryRow(ctx, `
			SELECT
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
			WHERE p.id = $1
			  AND p.deleted = FALSE
		`, postID).Scan(
			&post.ID,
			&post.UserID,
			&post.Body,
			&post.CreatedAt,
			&post.Deleted,
			&post.DeletedByAdmin,
			&post.Username,
			&post.UserAvatar,
		)

		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{
				"error": "Пост не найден",
			})
			return
		}

		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		posts := []models.Post{post}

		if err := enrichPosts(ctx, db, posts, viewerID); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		c.JSON(http.StatusOK, posts[0])
	}
}

func CreatePost(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()

		userID := getViewerID(c)

		if userID <= 0 {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Необходима авторизация",
			})
			return
		}

		c.Request.Body = http.MaxBytesReader(
			c.Writer,
			c.Request.Body,
			maxRequestSize,
		)

		if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
			var maxBytesError *http.MaxBytesError

			if errors.As(err, &maxBytesError) {
				c.JSON(http.StatusRequestEntityTooLarge, gin.H{
					"error": "Файл слишком большой. Максимальный размер — 300 МБ.",
				})
				return
			}

			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Некорректное тело запроса",
			})
			return
		}

		if c.Request.MultipartForm != nil {
			defer c.Request.MultipartForm.RemoveAll()
		}

		body := c.Request.FormValue("body")

		if strings.TrimSpace(body) == "" {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Пост не может быть пустым",
			})
			return
		}

		// JavaScript String.length считает UTF-16 code units.
		bodyLength := len(utf16.Encode([]rune(body)))

		if bodyLength > 10000 {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Пост не может превышать 10000 символов",
			})
			return
		}

		var files []*multipart.FileHeader

		if c.Request.MultipartForm != nil {
			files = c.Request.MultipartForm.File["files"]
		}

		if len(files) > maxPostFiles {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Можно загрузить не более 20 файлов",
			})
			return
		}

		for _, file := range files {
			if file.Size > maxPostFileSize {
				c.JSON(http.StatusRequestEntityTooLarge, gin.H{
					"error": "Файл слишком большой. Максимальный размер — 300 МБ.",
				})
				return
			}
		}

		var banned bool

		err := db.QueryRow(ctx, `
			SELECT banned
			FROM users
			WHERE id = $1
		`, userID).Scan(&banned)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		if banned {
			c.JSON(http.StatusForbidden, gin.H{
				"error": "Ваш аккаунт заблокирован. Вы не можете публиковать посты.",
			})
			return
		}

		uploadsDir, err := getUploadsDir()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		tx, err := db.Begin(ctx)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}
		defer tx.Rollback(ctx)

		createdPaths := make([]string, 0, len(files))
		committed := false

		defer func() {
			if !committed {
				for _, path := range createdPaths {
					_ = os.Remove(path)
				}
			}
		}()

		var post CreatedPost
		post.Files = make([]models.PostFile, 0)

		err = tx.QueryRow(ctx, `
			INSERT INTO posts (user_id, body)
			VALUES ($1, $2)
			RETURNING
				id,
				user_id,
				body,
				created_at,
				deleted,
				deleted_by_admin
		`, userID, body).Scan(
			&post.ID,
			&post.UserID,
			&post.Body,
			&post.CreatedAt,
			&post.Deleted,
			&post.DeletedByAdmin,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		for _, fileHeader := range files {
			filename, originalName, mimeType, size, fullPath, err := saveUploadedFile(fileHeader, uploadsDir)
			if err != nil {
				if strings.Contains(err.Error(), "Файл слишком большой") {
					c.JSON(http.StatusRequestEntityTooLarge, gin.H{
						"error": err.Error(),
					})
					return
				}

				c.JSON(http.StatusInternalServerError, gin.H{
					"error": err.Error(),
				})
				return
			}

			createdPaths = append(createdPaths, fullPath)

			var savedFile models.PostFile

			err = tx.QueryRow(ctx, `
				INSERT INTO post_files (
					post_id,
					file_url,
					file_type,
					original_name,
					mime_type,
					size_bytes
				)
				VALUES ($1, $2, $3, $4, $5, $6)
				RETURNING
					id,
					post_id,
					file_url,
					file_type,
					original_name,
					mime_type,
					size_bytes,
					created_at
			`,
				post.ID,
				"/uploads/"+filename,
				resolveFileType(mimeType),
				originalName,
				mimeType,
				size,
			).Scan(
				&savedFile.ID,
				&savedFile.PostID,
				&savedFile.FileURL,
				&savedFile.FileType,
				&savedFile.OriginalName,
				&savedFile.MimeType,
				&savedFile.SizeBytes,
				&savedFile.CreatedAt,
			)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{
					"error": err.Error(),
				})
				return
			}

			post.Files = append(post.Files, savedFile)
		}

		if err := tx.Commit(ctx); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		committed = true

		c.JSON(http.StatusCreated, post)
	}
}

func DeletePost(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()

		userID := getViewerID(c)

		if userID <= 0 {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Необходима авторизация",
			})
			return
		}

		postID, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Некорректный ID поста",
			})
			return
		}

		var (
			ownerID int
			body    string
			role    string
		)

		err = db.QueryRow(ctx, `
			SELECT
				p.user_id,
				p.body,
				u.role
			FROM posts p
			JOIN users u ON u.id = $2
			WHERE p.id = $1
		`, postID, userID).Scan(
			&ownerID,
			&body,
			&role,
		)

		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{
				"error": "Пост не найден",
			})
			return
		}

		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		byAdmin := role == "admin" && ownerID != userID

		if role != "admin" && ownerID != userID {
			c.JSON(http.StatusForbidden, gin.H{
				"error": "Нет доступа",
			})
			return
		}

		tx, err := db.Begin(ctx)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}
		defer tx.Rollback(ctx)

		_, err = tx.Exec(ctx, `
			UPDATE posts
			SET deleted = TRUE,
			    deleted_by_admin = $1
			WHERE id = $2
		`, byAdmin, postID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		if byAdmin {
			runes := []rune(body)
			preview := string(runes)

			if len(runes) > 60 {
				preview = string(runes[:60]) + "..."
			}

			_, err = tx.Exec(ctx, `
				INSERT INTO notifications (user_id, type, message)
				VALUES ($1, 'post_deleted_by_admin', $2)
			`,
				ownerID,
				fmt.Sprintf(
					"Ваш пост «%s» был удалён администратором.",
					preview,
				),
			)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{
					"error": err.Error(),
				})
				return
			}
		}

		if err := tx.Commit(ctx); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"ok":               true,
			"deleted_by_admin": byAdmin,
		})
	}
}

func UpdatePost(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		viewerID := getViewerID(c)
		if viewerID == 0 {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Необходима авторизация",
			})
			return
		}

		postID, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || postID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Некорректный ID поста",
			})
			return
		}

		c.Request.Body = http.MaxBytesReader(
			c.Writer,
			c.Request.Body,
			maxRequestSize,
		)

		if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Не удалось обработать данные формы",
			})
			return
		}

		if c.Request.MultipartForm != nil {
			defer c.Request.MultipartForm.RemoveAll()
		}

		body := c.Request.FormValue("body")

		if body == "" {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "body обязателен",
			})
			return
		}

		if strings.TrimSpace(body) == "" {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Пост не может быть пустым",
			})
			return
		}

		if len(utf16.Encode([]rune(body))) > 10000 {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Пост не может превышать 10000 символов",
			})
			return
		}

		var filesToDelete []int64

		filesToDeleteJSON := c.Request.FormValue("filesToDelete")
		if filesToDeleteJSON != "" {
			if err := json.Unmarshal(
				[]byte(filesToDeleteJSON),
				&filesToDelete,
			); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{
					"error": "Некорректный формат filesToDelete",
				})
				return
			}
		}

		uploadedFiles := c.Request.MultipartForm.File["files"]

		if len(uploadedFiles) > maxPostFiles {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Можно загрузить не более 20 файлов",
			})
			return
		}

		tx, err := db.Begin(c.Request.Context())
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "Не удалось начать транзакцию",
			})
			return
		}
		defer tx.Rollback(c.Request.Context())

		var (
			postUserID     int64
			postBody       string
			createdAt      time.Time
			deleted        bool
			deletedByAdmin bool
		)

		err = tx.QueryRow(
			c.Request.Context(),
			`
			SELECT
				user_id,
				body,
				created_at,
				deleted,
				deleted_by_admin
			FROM posts
			WHERE id = $1 AND deleted = FALSE
			`,
			postID,
		).Scan(
			&postUserID,
			&postBody,
			&createdAt,
			&deleted,
			&deletedByAdmin,
		)

		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{
				"error": "Пост не найден",
			})
			return
		}

		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "Ошибка получения поста",
			})
			return
		}

		if postUserID != int64(viewerID) {
			c.JSON(http.StatusForbidden, gin.H{
				"error": "Вы можете редактировать только свои посты",
			})
			return
		}

		_, err = tx.Exec(
			c.Request.Context(),
			`
			UPDATE posts
			SET body = $1, updated_at = NOW()
			WHERE id = $2
			`,
			body,
			postID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "Не удалось обновить пост",
			})
			return
		}

		if len(filesToDelete) > 0 {
			_, err = tx.Exec(
				c.Request.Context(),
				`
				DELETE FROM post_files
				WHERE id = ANY($1) AND post_id = $2
				`,
				filesToDelete,
				postID,
			)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{
					"error": "Не удалось удалить файлы поста",
				})
				return
			}
		}

		uploadsDir, err := getUploadsDir()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "Не удалось получить директорию загрузок",
			})
			return
		}

		var savedFilePaths []string

		for _, fileHeader := range uploadedFiles {
			filename, originalName, mimeType, size, filePath, err := saveUploadedFile(fileHeader, uploadsDir)
			if err != nil {
				for _, path := range savedFilePaths {
					_ = os.Remove(path)
				}

				c.JSON(http.StatusBadRequest, gin.H{
					"error": err.Error(),
				})
				return
			}

			savedFilePaths = append(savedFilePaths, filePath)

			fileType := resolveFileType(mimeType)
			fileURL := "/uploads/" + filename

			_, err = tx.Exec(
				c.Request.Context(),
				`
				INSERT INTO post_files (
					post_id,
					file_url,
					file_type,
					original_name,
					mime_type,
					size_bytes
				)
				VALUES ($1, $2, $3, $4, $5, $6)
				`,
				postID,
				fileURL,
				fileType,
				originalName,
				mimeType,
				size,
			)
			if err != nil {
				for _, path := range savedFilePaths {
					_ = os.Remove(path)
				}

				c.JSON(http.StatusInternalServerError, gin.H{
					"error": "Не удалось сохранить информацию о файле",
				})
				return
			}
		}

		rows, err := tx.Query(
			c.Request.Context(),
			`
			SELECT
				id,
				post_id,
				file_url,
				file_type,
				original_name,
				mime_type,
				size_bytes,
				created_at
			FROM post_files
			WHERE post_id = $1
			ORDER BY created_at ASC
			`,
			postID,
		)
		if err != nil {
			for _, path := range savedFilePaths {
				_ = os.Remove(path)
			}

			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "Не удалось получить файлы поста",
			})
			return
		}

		files := make([]models.PostFile, 0)

		for rows.Next() {
			var file models.PostFile

			if err := rows.Scan(
				&file.ID,
				&file.PostID,
				&file.FileURL,
				&file.FileType,
				&file.OriginalName,
				&file.MimeType,
				&file.SizeBytes,
				&file.CreatedAt,
			); err != nil {
				rows.Close()

				for _, path := range savedFilePaths {
					_ = os.Remove(path)
				}

				c.JSON(http.StatusInternalServerError, gin.H{
					"error": "Ошибка обработки файлов поста",
				})
				return
			}

			files = append(files, file)
		}

		if err := rows.Err(); err != nil {
			rows.Close()

			for _, path := range savedFilePaths {
				_ = os.Remove(path)
			}

			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "Ошибка чтения файлов поста",
			})
			return
		}

		rows.Close()

		if err := tx.Commit(c.Request.Context()); err != nil {
			for _, path := range savedFilePaths {
				_ = os.Remove(path)
			}

			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "Не удалось сохранить изменения",
			})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"id":               postID,
			"user_id":          postUserID,
			"body":             body,
			"created_at":       createdAt,
			"deleted":          deleted,
			"deleted_by_admin": deletedByAdmin,
			"files":            files,
		})
	}
}
