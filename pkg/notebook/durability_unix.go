//go:build !windows && !plan9 && !js && !wasip1

package notebook

import "os"

func syncDirectory(root *os.Root) error {
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
