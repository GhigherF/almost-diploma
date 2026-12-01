package main

import (
	"context"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
)

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func buildDSN() string {
	if url := os.Getenv("DATABASE_URL"); url != "" {
		return url
	}

	host := envOr("PGHOST", "127.0.0.1")
	port := envOr("PGPORT", "5433")
	user := envOr("PGUSER", "postgres")
	password := envOr("PGPASSWORD", "postgres")
	database := envOr("PGDATABASE", "microblog")

	return fmt.Sprintf(
		"postgres://%s:%s@%s:%s/%s?sslmode=disable",
		user,
		password,
		host,
		port,
		database,
	)
}

func ConnectDB() (*pgxpool.Pool, error) {
	db, err := pgxpool.New(context.Background(), buildDSN())
	if err != nil {
		return nil, err
	}

	if err := db.Ping(context.Background()); err != nil {
		db.Close()
		return nil, err
	}

	return db, nil
}
