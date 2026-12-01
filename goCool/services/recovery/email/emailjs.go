package email

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

func buildRecipientParams(toEmail, userName string, extra map[string]string) map[string]string {
	emailAddr := strings.ToLower(strings.TrimSpace(toEmail))
	name := strings.TrimSpace(userName)
	if name == "" {
		if at := strings.Index(emailAddr, "@"); at > 0 {
			name = emailAddr[:at]
		} else {
			name = "Пользователь"
		}
	}

	fromName := os.Getenv("EMAILJS_FROM_NAME")
	if fromName == "" {
		fromName = "Microblog"
	}

	params := map[string]string{
		"to_email":   emailAddr,
		"email":      emailAddr,
		"user_email": emailAddr,
		"recipient":  emailAddr,
		"to_name":    name,
		"user_name":  name,
		"reply_to":   emailAddr,
		"from_name":  fromName,
	}
	for k, v := range extra {
		params[k] = v
	}
	return params
}

func sendViaEmailJS(templateID string, templateParams map[string]string) error {
	payload := map[string]interface{}{
		"service_id":      os.Getenv("EMAILJS_SERVICE_ID"),
		"template_id":     templateID,
		"user_id":         os.Getenv("EMAILJS_PUBLIC_KEY"),
		"accessToken":     os.Getenv("EMAILJS_PRIVATE_KEY"),
		"template_params": templateParams,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Post(
		"https://api.emailjs.com/api/v1.0/email/send",
		"application/json",
		bytes.NewReader(body),
	)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("EmailJS status %d: %s", resp.StatusCode, string(respBody))
	}
	return nil
}

func frontendBase() string {
	base := os.Getenv("FRONTEND_URL")
	if base == "" {
		base = "http://localhost"
	}
	return strings.TrimRight(base, "/")
}

func SendPasswordResetEmail(toEmail, token, userName string) bool {
	resetLink := fmt.Sprintf("%s/reset-password?token=%s", frontendBase(), token)
	normalized := strings.ToLower(strings.TrimSpace(toEmail))
	params := buildRecipientParams(toEmail, userName, map[string]string{
		"new_email":          normalized,
		"verification_token": token,
		"token":              token,
		"reset_link":         resetLink,
		"verification_link":  resetLink,
		"subject":            "Сброс пароля",
		"message":            fmt.Sprintf("Сброс пароля. Токен: %s. Ссылка: %s", token, resetLink),
	})

	templateID := os.Getenv("EMAILJS_PASSWORD_RESET_TEMPLATE_ID")
	if templateID == "" {
		templateID = os.Getenv("EMAILJS_TEMPLATE_ID")
	}

	log.Println("[EMAIL] Отправка сброса пароля →", params["to_email"])
	if err := sendViaEmailJS(templateID, params); err != nil {
		log.Println("[EMAIL] Сброс пароля:", err)
		return false
	}
	log.Println("[EMAIL] Сброс пароля: OK")
	return true
}

func SendEmailChangeVerification(toEmail, token, newEmail, userName string) bool {
	normalizedNew := strings.ToLower(strings.TrimSpace(newEmail))
	if normalizedNew == "" {
		normalizedNew = strings.ToLower(strings.TrimSpace(toEmail))
	}
	verificationLink := fmt.Sprintf("%s/verify-email?token=%s", frontendBase(), token)
	params := buildRecipientParams(normalizedNew, userName, map[string]string{
		"new_email":          normalizedNew,
		"verification_token": token,
		"token":              token,
		"verification_link":  verificationLink,
		"subject":            "Подтверждение смены email",
		"message":            fmt.Sprintf("Токен для смены email: %s", token),
	})

	log.Println("[EMAIL] Отправка смены email →", normalizedNew)
	if err := sendViaEmailJS(os.Getenv("EMAILJS_TEMPLATE_ID"), params); err != nil {
		log.Println("[EMAIL] Смена email:", err)
		return false
	}
	log.Println("[EMAIL] Смена email: OK")
	return true
}
