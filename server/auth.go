package server

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/sys/unix"
)

func ResetPassword(db *sql.DB) (err error) {
	fd := int(os.Stdin.Fd())
	old, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return err
	}
	hidden := *old
	hidden.Lflag &^= unix.ECHO | unix.ISIG
	hidden.Lflag |= unix.ICANON
	if err = unix.IoctlSetTermios(fd, unix.TCSETS, &hidden); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, unix.IoctlSetTermios(fd, unix.TCSETS, old)) }()
	s := bufio.NewScanner(os.Stdin)
	fmt.Fprint(os.Stderr, "管理员新密码：")
	if !s.Scan() || len(s.Bytes()) == 0 || bytes.ContainsRune(s.Bytes(), '\x03') {
		return errors.New("未输入有效密码")
	}
	password := bytes.Clone(s.Bytes())
	fmt.Fprint(os.Stderr, "\n再次输入：")
	if !s.Scan() || !bytes.Equal(password, s.Bytes()) {
		return errors.New("两次密码不一致")
	}
	fmt.Fprintln(os.Stderr)
	return setPassword(db, password)
}

func setPassword(db *sql.DB, password []byte) error {
	hash, err := bcrypt.GenerateFromPassword(password, bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT OR REPLACE INTO admins VALUES(1,?)`, hash); err != nil {
		return err
	}
	if _, err = tx.Exec(`DELETE FROM web_sessions`); err != nil {
		return err
	}
	return tx.Commit()
}

func cookie(w http.ResponseWriter, name, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, MaxAge: age, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
}

func (n *Nodes) login(w http.ResponseWriter, r *http.Request) error {
	var hash []byte
	err := n.db.QueryRow(`SELECT password_hash FROM admins WHERE id=1`).Scan(&hash)
	if err == sql.ErrNoRows {
		return pages.ExecuteTemplate(w, "login", page{})
	}
	if err != nil {
		return err
	}
	nonce, err := r.Cookie("__Host-login")
	if r.Method == "GET" {
		token, _ := issue()
		cookie(w, "__Host-login", token, 600)
		return pages.ExecuteTemplate(w, "login", page{CSRF: token})
	}
	if err != nil || nonce.Value == "" || nonce.Value != r.PostForm.Get("csrf") {
		return forbidden
	}
	password := []byte(r.PostForm.Get("password"))
	if len(password) > 72 || bcrypt.CompareHashAndPassword(hash, password) != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(401)
		return pages.ExecuteTemplate(w, "login", page{CSRF: nonce.Value, Error: "密码错误，请重新输入。"})
	}
	token, digest := issue()
	// 校验期间可能已重置密码。
	var expires int64
	err = n.db.QueryRow(`INSERT INTO web_sessions SELECT ?,unixepoch()+43200 FROM admins WHERE password_hash=? RETURNING expires_at`, digest, hash).Scan(&expires)
	if err != nil {
		return err
	}
	cookie(w, "__Host-login", "", -1)
	cookie(w, "__Host-session", token, 43200)
	http.Redirect(w, r, "/", 303)
	return nil
}

func (n *Nodes) session(w http.ResponseWriter, r *http.Request) (string, error) {
	c, err := r.Cookie("__Host-session")
	if err != nil {
		return "", http.ErrNoCookie
	}
	hash := sha256.Sum256([]byte(c.Value))
	var expires int64
	err = n.db.QueryRow(`SELECT expires_at FROM web_sessions WHERE hash=? AND expires_at>unixepoch()`, hash[:]).Scan(&expires)
	if err == sql.ErrNoRows {
		return "", http.ErrNoCookie
	}
	if err != nil {
		return "", err
	}
	csrf := fmt.Sprintf("%x", sha256.Sum256(hash[:]))
	if r.Method == "POST" && csrf != r.PostForm.Get("csrf") {
		return "", forbidden
	}
	if r.Method == "POST" && r.URL.Path == "/logout" {
		if _, err = n.db.Exec(`DELETE FROM web_sessions WHERE hash=?`, hash[:]); err != nil {
			return "", err
		}
		cookie(w, "__Host-session", "", -1)
		return "", http.ErrNoCookie
	}
	return csrf, nil
}
