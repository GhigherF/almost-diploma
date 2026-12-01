package main

import (
	"content/handlers"
	"content/middleware"
	"content/websocket"
	"log"
	"os"
	"path/filepath"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
)

func main() {
	if err := godotenv.Load("../.env"); err != nil {
		if err := godotenv.Load(); err != nil {
			log.Println("Файл .env не найден, используются переменные окружения")
		}
	}

	db, err := ConnectDB()
	if err != nil {
		log.Fatal("Ошибка подключения к базе данных: ", err)
	}
	defer db.Close()

	hub := websocket.NewHub()

	uploadsDir, err := filepath.Abs("uploads")
	if err != nil {
		log.Fatal("Не удалось определить директорию uploads: ", err)
	}
	if err := os.MkdirAll(uploadsDir, 0755); err != nil {
		log.Fatal("Не удалось создать директорию uploads: ", err)
	}

	router := gin.Default()
	router.RedirectTrailingSlash = false
	router.Static("/uploads", uploadsDir)
	router.GET("/ws", gin.WrapF(hub.ServeWS))

	posts := router.Group("/posts")
	posts.Use(middleware.OptionalAuthMiddleware())
	{
		posts.GET("", handlers.GetPosts(db))
		posts.GET("/", handlers.GetPosts(db))
		posts.GET("/:id", handlers.GetPostById(db))
		posts.GET("/:id/comments", handlers.GetComments(db))
	}

	protectedPosts := router.Group("/posts")
	protectedPosts.Use(middleware.AuthMiddleware())
	{
		protectedPosts.POST("/:id/like", handlers.TogglePostLike(db, hub))
		protectedPosts.POST("", handlers.CreatePost(db))
		protectedPosts.POST("/", handlers.CreatePost(db))
		protectedPosts.PATCH("/:id", handlers.UpdatePost(db))
		protectedPosts.DELETE("/:id", handlers.DeletePost(db))
		protectedPosts.POST("/:id/view", handlers.MarkPostAsViewed(db, hub))
		protectedPosts.POST("/:id/comments", handlers.CreateComment(db, hub))
	}

	protectedComments := router.Group("/comments")
	protectedComments.Use(middleware.AuthMiddleware())
	{
		protectedComments.POST("/:id/like", handlers.ToggleCommentLike(db, hub))
		protectedComments.DELETE("/:id", handlers.DeleteComment(db, hub))
	}

	users := router.Group("/users")
	{
		usersOptional := users.Group("")
		usersOptional.Use(middleware.OptionalAuthMiddleware())
		{
			usersOptional.GET("", handlers.GetUsers(db))
			usersOptional.GET("/", handlers.GetUsers(db))
		}

		usersMe := users.Group("")
		usersMe.Use(middleware.AuthMiddleware())
		{
			usersMe.PATCH("/me", handlers.UpdateUserProfile(db))
			usersMe.GET("/me/liked-posts", handlers.GetLikedPosts(db))
			usersMe.GET("/:id/views", handlers.GetUserViews(db))
			usersMe.POST("/:id/subscribe", handlers.ToggleSubscription(db))
			usersMe.POST("/:id/ban", handlers.ToggleBan(db))
		}

		usersPublic := users.Group("")
		usersPublic.Use(middleware.OptionalAuthMiddleware())
		{
			usersPublic.GET("/:id/activity", handlers.GetUserActivity(db))
			usersPublic.GET("/:id/comments", handlers.GetUserComments(db))
			usersPublic.GET("/:id/posts", handlers.GetUserPosts(db))
			usersPublic.GET("/:id/followers", handlers.GetUserFollowers(db))
			usersPublic.GET("/:id/following", handlers.GetUserFollowing(db))
			usersPublic.GET("/:id", handlers.GetUserProfile(db))
		}
	}

	protectedNotifications := router.Group("/notifications")
	protectedNotifications.Use(middleware.AuthMiddleware())
	{
		protectedNotifications.GET("", handlers.GetNotifications(db))
		protectedNotifications.GET("/", handlers.GetNotifications(db))
		protectedNotifications.POST("/read", handlers.MarkNotificationsAsRead(db))
		protectedNotifications.DELETE("/:id", handlers.DeleteNotification(db))
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "3000"
	}

	log.Println("Content service запущен на порту", port)

	if err := router.Run(":" + port); err != nil {
		log.Fatal("Ошибка запуска сервера: ", err)
	}
}
