package handlers

import (
	"content/models"
	"content/websocket"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
)

func MarkPostAsViewed(db *pgxpool.Pool, hub *websocket.Hub) gin.HandlerFunc {
	return func(c *gin.Context) {
		postID, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || postID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Invalid post ID",
			})
			return
		}

		userID := int64(getViewerID(c))
		if userID <= 0 {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Unauthorized",
			})
			return
		}

		result, err := db.Exec(
			c.Request.Context(),
			`INSERT INTO post_views (post_id, user_id)
			 VALUES ($1, $2)
			 ON CONFLICT DO NOTHING`,
			postID,
			userID,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "Failed to mark post as viewed",
			})
			return
		}

		if result.RowsAffected() > 0 {
			var viewsCount int64

			err = db.QueryRow(
				c.Request.Context(),
				`SELECT COUNT(*)
				 FROM post_views
				 WHERE post_id = $1`,
				postID,
			).Scan(&viewsCount)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{
					"error": "Failed to count post views",
				})
				return
			}

			if hub != nil {
				hub.Broadcast(postID, gin.H{
					"type":        "view",
					"post_id":     postID,
					"views_count": viewsCount,
				})
			}
		}

		c.JSON(http.StatusOK, models.ViewResponse{
			OK: true,
		})
	}
}
