package handlers

import (
	"content/models"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
)

func GetNotifications(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := int64(getViewerID(c))

		if userID == 0 {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Необходима авторизация",
			})
			return
		}

		rows, err := db.Query(
			c.Request.Context(),
			`SELECT *
			 FROM notifications
			 WHERE user_id = $1
			 ORDER BY created_at DESC
			 LIMIT 50`,
			userID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}
		defer rows.Close()

		notifications := make([]map[string]interface{}, 0)

		for rows.Next() {
			values, err := rows.Values()
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{
					"error": err.Error(),
				})
				return
			}

			fieldDescriptions := rows.FieldDescriptions()
			notification := make(map[string]interface{}, len(values))

			for i, value := range values {
				notification[string(fieldDescriptions[i].Name)] = value
			}

			notifications = append(notifications, notification)
		}

		if err := rows.Err(); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		c.JSON(http.StatusOK, notifications)
	}
}

func MarkNotificationsAsRead(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := int64(getViewerID(c))

		if userID == 0 {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Необходима авторизация",
			})
			return
		}

		_, err := db.Exec(
			c.Request.Context(),
			`UPDATE notifications
			 SET is_read = TRUE
			 WHERE user_id = $1`,
			userID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		c.JSON(http.StatusOK, models.NotificationResponse{
			OK: true,
		})
	}
}

func DeleteNotification(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		notificationID, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Некорректный ID уведомления",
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

		_, err = db.Exec(
			c.Request.Context(),
			`DELETE FROM notifications
			 WHERE id = $1 AND user_id = $2`,
			notificationID,
			userID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		c.JSON(http.StatusOK, models.NotificationResponse{
			OK: true,
		})
	}
}
