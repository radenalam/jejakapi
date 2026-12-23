// Contoh minimal JejakAPI dengan SQLite di memori, tanpa perlu menyiapkan database.
//
//	JEJAKAPI_PASSWORD=rahasia go run ./examples/basic
//
// Panggil beberapa endpoint di bawah, lalu buka http://localhost:3000/jejakapi (username: admin).
package main

import (
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/gofiber/fiber/v2"
	"github.com/radenalam/jejakapi"
	"gorm.io/gorm"
)

type User struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

func main() {
	db, err := gorm.Open(sqlite.Open("file:demo?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		log.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		log.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&User{}); err != nil {
		log.Fatal(err)
	}
	db.Create(&[]User{{Name: "Alam"}, {Name: "Sari"}, {Name: "Budi"}})

	app := fiber.New()

	// Cukup ini untuk memasang JejakAPI
	if _, err := jejakapi.Install(app, db); err != nil {
		log.Println(err)
	}

	app.Get("/api/users", func(c *fiber.Ctx) error {
		var users []User
		if err := db.WithContext(c.UserContext()).Find(&users).Error; err != nil {
			return err
		}
		return c.JSON(users)
	})
	app.Get("/api/users/:id", func(c *fiber.Ctx) error {
		var user User
		if err := db.WithContext(c.UserContext()).First(&user, "id = ?", c.Params("id")).Error; err != nil {
			return fiber.NewError(fiber.StatusNotFound, "user not found")
		}
		return c.JSON(user)
	})
	app.Get("/api/report", func(c *fiber.Ctx) error {
		// Satu query per user: dashboard menandai query berulang seperti ini
		for id := 1; id <= 5; id++ {
			var user User
			db.WithContext(c.UserContext()).Limit(1).Find(&user, "id = ?", id)
		}
		time.Sleep(300 * time.Millisecond)
		return c.JSON(fiber.Map{"status": "done"})
	})
	app.Get("/api/broken", func(*fiber.Ctx) error {
		return fiber.NewError(fiber.StatusInternalServerError, "something went wrong")
	})

	go func() {
		if err := app.Listen(":3000"); err != nil {
			log.Fatal(err)
		}
	}()

	// Tunggu Ctrl+C atau SIGTERM. Shutdown juga menyimpan log yang masih antre.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	if err := app.Shutdown(); err != nil {
		log.Println(err)
	}
}
