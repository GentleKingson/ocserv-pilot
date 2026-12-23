package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/sys/unix"
)

func ResetPassword(ctx context.Context, db *sql.DB) (err error) {
	fd := int(os.Stdin.Fd())
	foreground, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP)
	if err != nil {
		return fmt.Errorf("管理员密码需要交互终端: %w", err)
	}
	if foreground != unix.Getpgrp() {
		return errors.New("请在终端前台运行管理员密码初始化")
	}
	old, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return fmt.Errorf("读取终端属性失败: %w", err)
	}
	hidden := *old
	hidden.Lflag &^= unix.ECHO
	hidden.Lflag |= unix.ICANON | unix.ISIG
	if err = unix.IoctlSetTermios(fd, unix.TCSETS, &hidden); err != nil {
		return fmt.Errorf("关闭密码回显失败: %w", err)
	}
	defer func() { err = errors.Join(err, unix.IoctlSetTermios(fd, unix.TCSETS, old)) }()
	// 只有 CLI 入口读取标准输入。中断时由调用线程恢复终端后退出。
	type input struct {
		password []byte
		err      error
	}
	done := make(chan input, 1)
	go func() {
		password, err := readPassword()
		done <- input{password, err}
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case result := <-done:
		if result.err != nil {
			return result.err
		}
		return setPassword(db, result.password)
	}
}

func readPassword() ([]byte, error) {
	s := bufio.NewScanner(os.Stdin)
	if _, err := fmt.Fprint(os.Stderr, "管理员新密码："); err != nil {
		return nil, fmt.Errorf("写入密码提示失败: %w", err)
	}
	if !s.Scan() || len(s.Bytes()) == 0 || bytes.ContainsRune(s.Bytes(), '\x03') {
		return nil, errors.New("未输入有效密码")
	}
	password := bytes.Clone(s.Bytes())
	if _, err := fmt.Fprint(os.Stderr, "\n再次输入："); err != nil {
		return nil, fmt.Errorf("写入确认提示失败: %w", err)
	}
	if !s.Scan() || !bytes.Equal(password, s.Bytes()) {
		return nil, errors.New("两次密码不一致")
	}
	fmt.Fprintln(os.Stderr)
	return password, nil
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
	err := n.read.QueryRow(`SELECT password_hash FROM admins WHERE id=1`).Scan(&hash)
	if err == sql.ErrNoRows {
		return pages.ExecuteTemplate(w, "login", page{})
	}
	if err != nil {
		return err
	}
	nonce, err := r.Cookie("__Host-login")
	if r.Method == "GET" {
		// 同一浏览器的标签页共享 Cookie，避免新页面使已打开的表单失效。
		var form page
		if err == nil && nonce.Value != "" {
			form.CSRF = nonce.Value
		} else {
			form.CSRF, _ = issue()
		}
		cookie(w, "__Host-login", form.CSRF, 600)
		if r.URL.Query().Get("expired") == "1" {
			form.Error = "登录表单已失效，请重新输入密码。若反复出现，请检查 HTTPS 和 Cookie 设置。"
		}
		return pages.ExecuteTemplate(w, "login", form)
	}
	if err != nil || nonce.Value == "" || nonce.Value != r.PostForm.Get("csrf") {
		// 刷新时只重放 GET。已有会话交给首页校验，避免重复登录。
		target := "/login?expired=1"
		if _, err := r.Cookie("__Host-session"); err == nil {
			target = "/"
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
		return nil
	}
	denied := func() error {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(401)
		return pages.ExecuteTemplate(w, "login", page{CSRF: nonce.Value, Error: "密码不正确，请重试。"})
	}
	password := []byte(r.PostForm.Get("password"))
	if len(password) > 72 || bcrypt.CompareHashAndPassword(hash, password) != nil {
		return denied()
	}
	token, digest := issue()
	// 校验期间可能已重置密码。
	var expires int64
	err = n.db.QueryRow(`INSERT INTO web_sessions SELECT ?,unixepoch()+43200 FROM admins WHERE password_hash=? RETURNING expires_at`, digest, hash).Scan(&expires)
	if err == sql.ErrNoRows {
		return denied()
	}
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
	err = n.read.QueryRow(`SELECT expires_at FROM web_sessions WHERE hash=? AND expires_at>unixepoch()`, hash[:]).Scan(&expires)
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
