import os
import re
import sqlite3
import unittest
from datetime import UTC, datetime, timedelta
from unittest.mock import patch

with patch.dict(os.environ, RUUVIDASH_DATABASE_PATH=":memory:"):
    from app import app as server


ADMIN = "/supersecretadmin"


class AdminTests(unittest.TestCase):
    def setUp(self):
        self.client = server.app.test_client()
        self.password = "tést password"
        self.enterContext(patch.object(server, "ADMIN_PASSWORD", self.password))
        self.enterContext(patch.dict(server.RTags, {"sensor": None}, clear=True))
        self.enterContext(patch.dict(server.tag_names, clear=True))
        self.db = sqlite3.connect(":memory:")
        self.addCleanup(self.db.close)
        self.enterContext(patch.object(server, "dbconn", self.db))
        self.db.execute("CREATE TABLE data (mac TEXT, date TEXT)")
        self.db.execute("INSERT INTO data VALUES ('old', datetime('now', '-30 days'))")
        self.db.execute("INSERT INTO data VALUES ('recent', datetime('now'))")
        self.db.commit()

    def token(self, client):
        page = client.get(ADMIN).get_data(as_text=True)
        return re.search(r'name="csrf_token" value="([^"]+)"', page)[1]

    def login(self):
        token = self.token(self.client)
        response = self.client.post(
            ADMIN,
            data={
                "action": "login",
                "password": self.password,
                "csrf_token": token,
            },
        )
        self.assertEqual(response.status_code, 303)
        self.assertEqual(response.location, ADMIN)
        new_token = self.token(self.client)
        self.assertNotEqual(token, new_token)
        return new_token

    def assert_data_intact(self):
        self.assertEqual(self.db.execute("SELECT COUNT(*) FROM data").fetchone(), (2,))
        self.assertEqual(server.tag_names, {})

    def test_blank_password_disables_admin(self):
        for password in (None, "", "   "):
            with (
                self.subTest(password=password),
                patch.object(server, "ADMIN_PASSWORD", password),
            ):
                self.assertEqual(self.client.get(ADMIN).status_code, 404)
                self.assertEqual(
                    self.client.post(ADMIN, data={"weeks": 0}).status_code, 404
                )
        self.assert_data_intact()

    def test_anonymous_requests_cannot_view_or_change_settings(self):
        response = self.client.get(
            ADMIN,
            query_string={
                "pass": self.password,
                "weeks": 0,
                "tag:sensor": "changed",
            },
        )
        self.assertNotIn(b"Prune history", response.data)
        token = self.token(self.client)
        for action in ("rename", "prune"):
            response = self.client.post(
                ADMIN,
                data={
                    "action": action,
                    "csrf_token": token,
                    "weeks": 0,
                    "tag:sensor": "changed",
                },
            )
            self.assertEqual(response.status_code, 403)
        response = self.client.post(
            ADMIN,
            data={
                "action": "login",
                "password": "incorrect",
                "csrf_token": token,
            },
        )
        self.assertEqual(response.status_code, 401)
        self.assert_data_intact()

    def test_authenticated_changes_require_post_and_session_token(self):
        token = self.login()
        self.client.get(
            ADMIN,
            query_string={"pass": self.password, "weeks": 0, "tag:sensor": "changed"},
        )
        for invalid_token in ("", "invalid", self.token(server.app.test_client())):
            response = self.client.post(
                ADMIN,
                data={
                    "action": "prune",
                    "weeks": 0,
                    "csrf_token": invalid_token,
                },
            )
            self.assertEqual(response.status_code, 403)
        for weeks in ("", "-1", "1.5"):
            response = self.client.post(
                ADMIN, data={"action": "prune", "weeks": weeks, "csrf_token": token}
            )
            self.assertEqual(response.status_code, 400)
        self.assert_data_intact()

    def test_sign_in_lasts_ninety_days(self):
        self.login()
        cookie = self.client.get_cookie("__Host-ruuvidash-admin")
        lifetime = cookie.expires - datetime.now(UTC)
        self.assertGreater(lifetime, timedelta(days=89))
        self.assertLessEqual(lifetime, timedelta(days=90))

    def test_rename_prune_and_logout(self):
        token = self.login()
        response = self.client.post(
            ADMIN,
            data={
                "action": "rename",
                "csrf_token": token,
                "tag:sensor": " Kitchen ",
                "weeks": 0,
            },
        )
        self.assertEqual(response.status_code, 303)
        self.assertEqual(server.tag_names, {"sensor": "Kitchen"})
        self.assertEqual(self.db.execute("SELECT COUNT(*) FROM data").fetchone(), (2,))
        response = self.client.post(
            ADMIN,
            data={
                "action": "prune",
                "csrf_token": token,
                "weeks": 1,
            },
            follow_redirects=True,
        )
        self.assertIn(b"Old readings removed.", response.data)
        self.assertEqual(
            self.db.execute("SELECT mac FROM data").fetchall(), [("recent",)]
        )
        self.assertTrue(response.cache_control.no_store)
        self.assertEqual(
            self.client.post(
                ADMIN, data={"action": "logout", "csrf_token": token}
            ).status_code,
            303,
        )
        self.assertNotIn(b"Prune history", self.client.get(ADMIN).data)
        self.assertEqual(
            self.client.post(
                ADMIN, data={"action": "prune", "csrf_token": token, "weeks": 0}
            ).status_code,
            403,
        )
