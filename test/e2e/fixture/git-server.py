"""Serve the isolated Git fixture with HTTP Basic authentication."""

import base64
import functools
from http.server import CGIHTTPRequestHandler, ThreadingHTTPServer


class PrivateGitHandler(CGIHTTPRequestHandler):
    """Require credentials before delegating Git requests to the CGI backend."""

    def authenticated(self):
        expected = "Basic " + base64.b64encode(b"fixture-user:fixture-private-token").decode()
        if self.headers.get("Authorization") != expected:
            self.send_response(401)
            self.send_header("WWW-Authenticate", 'Basic realm="private-git-fixture"')
            self.end_headers()
            self.wfile.write(b"Authentication required")
            return False
        return True

    def do_GET(self):
        if self.authenticated():
            super().do_GET()

    def do_POST(self):
        if self.authenticated():
            super().do_POST()


ThreadingHTTPServer(("0.0.0.0", 8080), functools.partial(PrivateGitHandler, directory="/http")).serve_forever()
