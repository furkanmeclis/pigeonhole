//go:build windows

package clients

import (
	"errors"
	"io/fs"

	"golang.org/x/sys/windows"
)

// ownedByUser refuses files owned by another unprivileged account. Files owned by the current
// user, the Administrators group (what an elevated process creates on Windows Server and
// some managed PCs) or SYSTEM are accepted: those can change the file anyway.
func ownedByUser(path string, _ fs.FileInfo) error {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	if owner.Equals(tu.User.Sid) || owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) || owner.IsWellKnown(windows.WinLocalSystemSid) {
		return nil
	}
	return errors.New("owned by another account")
}
