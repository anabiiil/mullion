package app

import "errors"

func mkfifo(path string) error { return errors.New("no fifos on Windows") }
