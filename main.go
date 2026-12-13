package main

import (
	"log"

	"github.com/egoist/mygo"
)

func main() {
	if !preparePlatformApp() {
		return
	}
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
