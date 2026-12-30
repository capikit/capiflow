//go:build !unix

package store

func giveToFolder(string) error { return nil }
