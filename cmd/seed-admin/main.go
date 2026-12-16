package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/argon2"
)

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, 2, 64*1024, 4, 32)
	return fmt.Sprintf("%s:%s", base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(hash)), nil
}

func main() {
	dbURL := os.Getenv("DATABASE_URL")
	username := os.Getenv("ADMIN_USER")
	password := os.Getenv("ADMIN_PASS")
	email := os.Getenv("ADMIN_EMAIL")

	if dbURL == "" || username == "" || len(password) < 8 {
		log.Fatal("DATABASE_URL, ADMIN_USER, and ADMIN_PASS (min 8 chars) are required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		log.Fatalf("db connect failed: %v", err)
	}
	defer pool.Close()

	pwHash, err := hashPassword(password)
	if err != nil {
		log.Fatalf("hash failed: %v", err)
	}

	var roleID int
	if err := pool.QueryRow(ctx, `SELECT id FROM roles WHERE code = 'super_admin'`).Scan(&roleID); err != nil {
		log.Fatalf("super_admin role not found: %v", err)
	}

	_, err = pool.Exec(ctx, `
		INSERT INTO admins (username, email, password_hash, role_id, status)
		VALUES ($1, NULLIF($2, ''), $3, $4, 'active')
		ON CONFLICT (username) DO UPDATE
		SET password_hash = EXCLUDED.password_hash, role_id = EXCLUDED.role_id, status = 'active'
	`, username, email, pwHash, roleID)
	if err != nil {
		log.Fatalf("create admin failed: %v", err)
	}

	fmt.Printf("Super admin '%s' created/updated successfully.\n", username)
}