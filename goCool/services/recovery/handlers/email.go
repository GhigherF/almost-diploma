package handlers

import (
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"recovery/email"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type EmailHandler struct {
	DB *pgxpool.Pool
}

func NewEmailHandler(db *pgxpool.Pool) *EmailHandler {
	return &EmailHandler{DB: db}
}

type changeRequestBody struct {
	NewEmail string `json:"new_email"`
}

type verifyBody struct {
	Token string `json:"token"`
}

func (h *EmailHandler) ChangeRequest(c *gin.Context) {
	userIDVal, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Токен не предоставлен"})
		return
	}
	userID, ok := userIDVal.(int)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Токен недействителен или истёк"})
		return
	}

	var req changeRequestBody
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.NewEmail) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "new_email обязателен"})
		return
	}

	newEmail := strings.TrimSpace(req.NewEmail)
	if !validateEmail(newEmail) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Неверный формат email"})
		return
	}
	newEmail = strings.ToLower(newEmail)

	ctx := c.Request.Context()

	var currentEmail, userName string
	err := h.DB.QueryRow(
		ctx,
		`SELECT email, nick FROM users WHERE id = $1`,
		userID,
	).Scan(&currentEmail, &userName)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Пользователь не найден"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка сервера"})
		return
	}

	if strings.EqualFold(currentEmail, newEmail) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Новый email совпадает с текущим"})
		return
	}

	var existingID int
	err = h.DB.QueryRow(
		ctx,
		`SELECT id FROM users WHERE email = $1 AND id != $2`,
		newEmail, userID,
	).Scan(&existingID)
	if err == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Этот email уже используется другим пользователем"})
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка сервера"})
		return
	}

	token, err := randomTokenHex(32)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка сервера"})
		return
	}

	expiresAt := time.Now().Add(30 * time.Minute)

	if _, err := h.DB.Exec(ctx, `DELETE FROM email_change_tokens WHERE user_id = $1`, userID); err != nil {
		log.Println("[EMAIL] delete old tokens:", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка сервера"})
		return
	}

	if _, err := h.DB.Exec(
		ctx,
		`INSERT INTO email_change_tokens (user_id, token, new_email, expires_at)
		 VALUES ($1, $2, $3, $4)`,
		userID, token, newEmail, expiresAt,
	); err != nil {
		log.Println("[EMAIL] insert token:", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка сервера"})
		return
	}

	emailSent := email.SendEmailChangeVerification(newEmail, token, newEmail, userName)
	if !emailSent {
		log.Println("[EMAIL] ⚠️ Email не был отправлен, но токен создан")
	}

	message := "Письмо с подтверждением отправлено на новый email"
	if !emailSent {
		message = "Токен создан, но письмо не было отправлено. Проверьте настройки email."
	}

	c.JSON(http.StatusOK, gin.H{
		"success":   true,
		"message":   message,
		"emailSent": emailSent,
	})
}

func (h *EmailHandler) Verify(c *gin.Context) {
	var req verifyBody
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Token) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "token обязателен"})
		return
	}

	ctx := c.Request.Context()
	token := strings.TrimSpace(req.Token)

	var userID int
	var newEmail string
	var expiresAt time.Time
	err := h.DB.QueryRow(
		ctx,
		`SELECT user_id, new_email, expires_at FROM email_change_tokens WHERE token = $1`,
		token,
	).Scan(&userID, &newEmail, &expiresAt)

	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Неверный или истёкший токен"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка сервера"})
		return
	}

	if time.Now().After(expiresAt) {
		_, _ = h.DB.Exec(ctx, `DELETE FROM email_change_tokens WHERE token = $1`, token)
		c.JSON(http.StatusBadRequest, gin.H{"error": "Токен истёк"})
		return
	}

	if _, err := h.DB.Exec(
		ctx,
		`UPDATE users SET email = $1 WHERE id = $2`,
		newEmail, userID,
	); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка сервера"})
		return
	}

	_, _ = h.DB.Exec(ctx, `DELETE FROM email_change_tokens WHERE token = $1`, token)

	c.JSON(http.StatusOK, gin.H{
		"success":  true,
		"message":  "Email успешно изменён",
		"newEmail": newEmail,
	})
}
