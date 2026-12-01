package handlers

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"recovery/email"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

type PasswordHandler struct {
	DB *pgxpool.Pool
}

func NewPasswordHandler(db *pgxpool.Pool) *PasswordHandler {
	return &PasswordHandler{DB: db}
}

var emailRegex = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

func validateEmail(emailAddr string) bool {
	return emailRegex.MatchString(emailAddr)
}

func validatePassword(password string) (bool, string) {
	if password == "" || len(password) < 8 {
		return false, "Пароль должен содержать минимум 8 символов"
	}
	if matched, _ := regexp.MatchString(`[a-z]`, password); !matched {
		return false, "Пароль должен содержать хотя бы одну строчную букву"
	}
	if matched, _ := regexp.MatchString(`[A-Z]`, password); !matched {
		return false, "Пароль должен содержать хотя бы одну заглавную букву"
	}
	if matched, _ := regexp.MatchString(`\d`, password); !matched {
		return false, "Пароль должен содержать хотя бы одну цифру"
	}
	return true, ""
}

func randomTokenHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

type forgotPasswordRequest struct {
	Email string `json:"email"`
}

type resetPasswordRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

func (h *PasswordHandler) ForgotPassword(c *gin.Context) {
	var req forgotPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Email) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "email обязателен"})
		return
	}

	if !validateEmail(strings.TrimSpace(req.Email)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Некорректный email"})
		return
	}

	normalizedEmail := strings.ToLower(strings.TrimSpace(req.Email))
	ctx := c.Request.Context()

	var userID int
	var nick, userEmail string
	err := h.DB.QueryRow(
		ctx,
		`SELECT id, nick, email FROM users WHERE email = $1`,
		normalizedEmail,
	).Scan(&userID, &nick, &userEmail)

	if err == nil {
		token, err := randomTokenHex(32)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка сервера"})
			return
		}

		expiresAt := time.Now().Add(1 * time.Hour)

		if _, err := h.DB.Exec(ctx, `DELETE FROM password_reset_tokens WHERE user_id = $1`, userID); err != nil {
			log.Println("[AUTH] delete old reset tokens:", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка сервера"})
			return
		}

		if _, err := h.DB.Exec(
			ctx,
			`INSERT INTO password_reset_tokens (user_id, token, expires_at) VALUES ($1, $2, $3)`,
			userID, token, expiresAt,
		); err != nil {
			log.Println("[AUTH] insert reset token:", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка сервера"})
			return
		}

		if !email.SendPasswordResetEmail(userEmail, token, nick) {
			log.Println("[AUTH] password reset email failed, token created")
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка сервера"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Если аккаунт с таким email существует, письмо с инструкциями отправлено",
	})
}

func (h *PasswordHandler) ResetPassword(c *gin.Context) {
	var req resetPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Token == "" || req.Password == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "token и password обязательны"})
		return
	}

	if ok, msg := validatePassword(req.Password); !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}

	ctx := c.Request.Context()

	var userID int
	var expiresAt time.Time
	err := h.DB.QueryRow(
		ctx,
		`SELECT user_id, expires_at FROM password_reset_tokens WHERE token = $1`,
		req.Token,
	).Scan(&userID, &expiresAt)

	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Неверный или истёкший токен"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка сервера"})
		return
	}

	if time.Now().After(expiresAt) {
		_, _ = h.DB.Exec(ctx, `DELETE FROM password_reset_tokens WHERE token = $1`, req.Token)
		c.JSON(http.StatusBadRequest, gin.H{"error": "Токен истёк"})
		return
	}

	hashed, err := bcrypt.GenerateFromPassword([]byte(req.Password), 10)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка хеширования пароля"})
		return
	}

	if _, err := h.DB.Exec(
		ctx,
		`UPDATE users SET hashed_password = $1 WHERE id = $2`,
		string(hashed), userID,
	); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка сервера"})
		return
	}

	_, _ = h.DB.Exec(ctx, `DELETE FROM password_reset_tokens WHERE token = $1`, req.Token)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Пароль успешно изменён",
	})
}
