"""Exercise the release builder without a Docker daemon or publishing anything."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
import concurrent.futures

ROOT = Path(__file__).resolve().parents[2]
class BuildTests(unittest.TestCase):
    def test_builder_increments_and_exports_matching_version(self):
        with tempfile.TemporaryDirectory() as td:
            base=Path(td); out=base/'exports'; bindir=base/'bin'; bindir.mkdir()
            docker=bindir/'docker'
            docker.write_text('#!/bin/sh\nif [ "$1" = save ]; then printf "%s" "$2"; fi\n')
            docker.chmod(0o755)
            env={**os.environ,'PATH':str(bindir)+':'+os.environ['PATH'],'WSM_DOCKER_OUTPUT_DIR':str(out)}
            for number in [1,2]:
                result=subprocess.run(['bash',str(ROOT/'make-wsm-docker.sh')],env=env,capture_output=True,text=True,check=True)
                version=(out/'.wsm-build-version').read_text().strip()
                self.assertTrue(version.endswith(f'-{number:06d}'))
                self.assertIn('Image: wisemed-wsm:'+version,result.stdout)
                import gzip
                self.assertEqual(gzip.decompress((out/f'wisemed-wsm-{version}.tar.gz').read_bytes()).decode(),'wisemed-wsm:'+version)

    def test_concurrent_reservations_recover_from_archives(self):
        with tempfile.TemporaryDirectory() as td:
            (Path(td)/'wisemed-wsm-20990101-000000-000050.tar.gz').touch()
            def reserve(_):
                return subprocess.check_output(['python3',str(ROOT/'wsm-server/scripts/next-docker-version.py'),td],text=True).strip()
            with concurrent.futures.ThreadPoolExecutor(max_workers=4) as pool:
                versions=list(pool.map(reserve, range(4)))
            self.assertEqual(sorted(versions),[f'20990101-000000-{n:06d}' for n in range(51,55)])

if __name__=='__main__': unittest.main()
