package main

import (
	"context"
	"log"
	"os"
	"time"

	"recovery/handlers"
	"recovery/middleware"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
)

func main() {
	if err := godotenv.Load("../.env"); err != nil {
		log.Println("Файл .env не найден, используются переменные окружения")
	}

	db, err := ConnectDB()
	if err != nil {
		panic(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := db.Ping(ctx); err != nil {
		log.Fatal("PostgreSQL недоступен: ", err)
	}

	log.Println("Подключение к PostgreSQL успешно")

	passwordHandler := handlers.NewPasswordHandler(db)
	emailHandler := handlers.NewEmailHandler(db)

	router := gin.Default()

	auth := router.Group("/auth")
	{
		auth.POST("/forgot-password", passwordHandler.ForgotPassword)
		auth.POST("/reset-password", passwordHandler.ResetPassword)
	}

	emailGroup := router.Group("/email")
	{
		emailGroup.POST("/change-request", middleware.AuthMiddleware(), emailHandler.ChangeRequest)
		emailGroup.POST("/verify", emailHandler.Verify)
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8082"
	}

	log.Println("Recovery service запущен на порту", port)

	if err := router.Run(":" + port); err != nil {
		log.Fatal("Ошибка запуска сервера: ", err)
	}
}
