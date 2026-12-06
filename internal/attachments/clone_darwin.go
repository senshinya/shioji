//go:build darwin

package attachments

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// cloneOrCopyFile attempts an APFS copy-on-write clonefile first so duplicate
// attachments inside the same workspace consume zero extra disk blocks and never
// alias storage if mutated externally, falling back to a regular file copy.
func cloneOrCopyFile(src, dst string) error {
	if err := unix.Clonefile(src, dst, unix.CLONE_NOFOLLOW); err == nil {
		_ = os.Chmod(dst, 0600)
		return nil
	}
	return copyFileAtomic(src, dst)
}

func copyFileAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".clone.tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err = out.Sync(); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err = out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err = os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
