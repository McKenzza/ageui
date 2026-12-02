import os
import secrets
import ssl
from html import escape
from http.cookies import SimpleCookie
from pathlib import Path
from urllib.parse import parse_qs, urlsplit
from wsgiref.simple_server import make_server

from ldap3 import NONE, Connection, Server, Tls
from ldap3.core.exceptions import LDAPException, LDAPInvalidCredentialsResult
from ldap3.utils.dn import escape_rdn

ROOT = Path(__file__).resolve().parent
COOKIE_AGE = 400 * 24 * 60 * 60
ASSETS = {
    "/": ("index.html", "text/html; charset=utf-8"),
    "/jobs.js": ("jobs.js", "text/javascript; charset=utf-8"),
    "/style.css": ("style.css", "text/css; charset=utf-8"),
}


class Directory:
    def __init__(self, uri, user_dn, ca_file=None):
        endpoint = urlsplit(uri)
        if endpoint.scheme not in {"ldap", "ldaps"} or not endpoint.hostname:
            raise ValueError("LDAP_URI must use ldap:// or ldaps://")
        if user_dn.count("{username}") != 1:
            raise ValueError("LDAP_USER_DN must contain one {username} placeholder")
        self.start_tls = endpoint.scheme == "ldap"
        self.user_dn = user_dn
        self.server = Server(
            endpoint.hostname,
            port=endpoint.port,
            use_ssl=not self.start_tls,
            tls=Tls(validate=ssl.CERT_REQUIRED, ca_certs_file=ca_file),
            connect_timeout=5,
            get_info=NONE,
        )

    def authenticate(self, username, password):
        if not username or not password or "\x00" in username or "\x00" in password:
            return False
        connection = Connection(
            self.server,
            user=self.user_dn.replace("{username}", escape_rdn(username)),
            password=password,
            auto_referrals=False,
            auto_escape=False,
            raise_exceptions=True,
            receive_timeout=5,
        )
        try:
            if self.start_tls and not connection.start_tls():
                raise LDAPException("StartTLS failed")
            return connection.bind()
        except LDAPInvalidCredentialsResult:
            return False
        finally:
            connection.unbind()


class Application:
    def __init__(self, directory, origin):
        endpoint = urlsplit(origin)
        if endpoint.scheme != "https" and origin != "http://127.0.0.1:8000":
            raise ValueError("AGEUI_ORIGIN must use HTTPS or http://127.0.0.1:8000")
        self.directory = directory
        self.origin = origin
        self.secure = endpoint.scheme == "https"
        self.sessions = set()

    def cookie(self, value="", max_age=0):
        cookie = SimpleCookie()
        cookie["ageui_session"] = value
        session = cookie["ageui_session"]
        session["path"] = "/"
        session["httponly"] = True
        session["samesite"] = "Lax"
        session["max-age"] = max_age
        session["secure"] = self.secure
        return ("Set-Cookie", session.OutputString())

    def __call__(self, environ, start_response):
        def respond(status, body=b"", content_type="text/plain; charset=utf-8", headers=()):
            start_response(status, [
                ("Content-Type", content_type),
                ("Cache-Control", "no-store"),
                ("X-Content-Type-Options", "nosniff"),
                ("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'"),
                *headers,
            ])
            return [body] if environ["REQUEST_METHOD"] != "HEAD" else []

        def redirect(path, *headers):
            return respond("303 See Other", headers=(("Location", path), *headers))

        def login(status="200 OK", message=""):
            page = (ROOT / "login.html").read_text(encoding="utf-8")
            return respond(status, page.replace("{{message}}", escape(message)).encode(), "text/html; charset=utf-8")

        path = environ["PATH_INFO"]
        method = environ["REQUEST_METHOD"]
        cookies = SimpleCookie(environ.get("HTTP_COOKIE", ""))
        session = cookies.get("ageui_session")
        token = session.value if session else ""
        signed_in = token in self.sessions

        if method in {"GET", "HEAD"}:
            if path == "/login":
                return redirect("/") if signed_in else login()
            if path in ASSETS:
                if path != "/style.css" and not signed_in:
                    return redirect("/login")
                name, content_type = ASSETS[path]
                headers = (self.cookie(token, COOKIE_AGE),) if path == "/" else ()
                return respond("200 OK", (ROOT / "dist" / name).read_bytes(), content_type, headers)
            return respond("404 Not Found")

        if method != "POST" or path not in {"/login", "/logout"}:
            return respond("404 Not Found")
        if environ.get("HTTP_ORIGIN") != self.origin:
            return respond("403 Forbidden")
        if path == "/logout":
            self.sessions.discard(token)
            return redirect("/login", self.cookie())

        try:
            size = int(environ.get("CONTENT_LENGTH") or "0")
            if not 0 < size <= 8192 or environ.get("CONTENT_TYPE") != "application/x-www-form-urlencoded":
                return login("400 Bad Request", "Некорректная форма входа.")
            fields = parse_qs(environ["wsgi.input"].read(size).decode(), max_num_fields=2)
            username, = fields.get("username", [])
            password, = fields.get("password", [])
        except ValueError:
            return login("400 Bad Request", "Введите имя пользователя и пароль.")

        try:
            if not self.directory.authenticate(username, password):
                return login("401 Unauthorized", "Неверное имя пользователя или пароль.")
        except (LDAPException, OSError):
            return login("503 Service Unavailable", "Каталог LDAP временно недоступен.")

        self.sessions.discard(token)
        token = secrets.token_urlsafe(32)
        self.sessions.add(token)
        return redirect("/", self.cookie(token, COOKIE_AGE))


if __name__ == "__main__":
    directory = Directory(os.environ["LDAP_URI"], os.environ["LDAP_USER_DN"], os.getenv("LDAP_CA_FILE"))
    application = Application(directory, os.getenv("AGEUI_ORIGIN", "http://127.0.0.1:8000"))
    with make_server("127.0.0.1", 8000, application) as server:
        server.serve_forever()
