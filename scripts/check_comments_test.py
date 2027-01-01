import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


SCRIPTS = Path(__file__).resolve().parent
AXON = 'apps/axon/main.go'
ROOT = 'main.go'
LEGACY = '// imported prose'


class CheckCommentsTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.repo = Path(directory.name)
        shutil.copytree(SCRIPTS / 'commentlint', self.repo / 'scripts/commentlint')
        shutil.copy(SCRIPTS / 'check_comments.py', self.repo / 'scripts')
        self.write('go.mod', 'module example.test/root\n\ngo 1.27\n')
        self.write('apps/axon/go.mod', 'module example.test/axon\n\ngo 1.27\n')
        self.write(ROOT, 'package main\n')
        self.write(AXON, f'package main\n\n{LEGACY}\n')
        self.write('scripts/comments.lock', '{}\n')
        self.write('scripts/axon-comments.lock', json.dumps({AXON: ['45bf35ee6f68d9653977']}) + '\n')
        subprocess.run(['git', 'init', '-q', self.repo], check=True)

    def write(self, path, text):
        target = self.repo / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(text)

    def check(self, *args):
        return subprocess.run(
            [sys.executable, 'scripts/check_comments.py', *args],
            cwd=self.repo, capture_output=True, text=True,
        )

    def assert_rejected(self, location):
        for args in ((), ('--shrink',)):
            before = (self.repo / 'scripts/axon-comments.lock').read_bytes()
            result = self.check(*args)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(location, result.stdout)
            self.assertIn('New comments', result.stderr)
            self.assertEqual((self.repo / 'scripts/axon-comments.lock').read_bytes(), before)

    def test_accepts_recorded_import(self):
        result = self.check()
        self.assertEqual((result.returncode, result.stdout), (0, ''), result.stderr)

    def test_rejects_new_comment_beside_imported_one(self):
        self.write(AXON, f'package main\n\n{LEGACY}\n\n// new prose\n')
        self.assert_rejected(f'{AXON}:5: // new prose')

    def test_rejects_replaced_comment(self):
        self.write(AXON, 'package main\n\n// reworded prose\n')
        self.assert_rejected(f'{AXON}:3: // reworded prose')

    def test_rejects_second_copy_of_imported_comment(self):
        self.write(AXON, f'package main\n\n{LEGACY}\n\n{LEGACY}\n')
        self.assert_rejected(f'{AXON}:5: {LEGACY}')

    def test_rejects_imported_comment_in_other_files(self):
        for path in ('apps/axon/new.go', ROOT):
            with self.subTest(path=path):
                self.write(path, f'package main\n\n{LEGACY}\n')
                self.assert_rejected(f'{path}:3: {LEGACY}')
                (self.repo / path).unlink()

    def test_rejects_new_shell_comment_in_import(self):
        self.write('apps/axon/run.sh', '#!/bin/sh\n# new prose\n')
        self.assert_rejected('apps/axon/run.sh:2: # new prose')

    def test_import_baseline_cannot_exempt_other_paths(self):
        self.write(ROOT, f'package main\n\n{LEGACY}\n')
        self.write('scripts/axon-comments.lock', json.dumps({
            AXON: ['45bf35ee6f68d9653977'], ROOT: ['45bf35ee6f68d9653977'],
        }))
        result = self.check()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(ROOT, result.stderr)

    def test_retired_comment_cannot_return(self):
        self.write(AXON, 'package main\n')
        stale = self.check()
        self.assertNotEqual(stale.returncode, 0)
        self.assertIn('--shrink', stale.stderr)
        self.assertEqual(self.check('--shrink').returncode, 0)
        self.assertEqual(self.check().returncode, 0)
        self.write(AXON, f'package main\n\n{LEGACY}\n')
        self.assert_rejected(f'{AXON}:3: {LEGACY}')


if __name__ == '__main__':
    unittest.main()
