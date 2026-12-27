"""Offline checks for daily RU refresh, transaction boundaries and boot fallback."""
import io
import subprocess
import sys
import tempfile
import unittest
from contextlib import ExitStack, redirect_stderr
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parent))
import render_configs as renderer
import ru_list_load as loader


def zone(octet):
    return "".join(f"10.{octet}.{i//256}.{i%256}/32\n" for i in range(1000))


class SplitRefreshTest(unittest.TestCase):
    def setUp(self):
        stack = ExitStack()
        self.addCleanup(stack.close)
        root = Path(stack.enter_context(tempfile.TemporaryDirectory()))
        stack.enter_context(patch.multiple(
            loader, DIR=root, ZONE=root/"ru.zone",
            CACHE_META=root/"ru.zone.metadata.json", STATUS=root/"ru-split-status.json",
            FALLBACK=root/"bundled", ENV=root/"split.env"))
        self.log = stack.enter_context(redirect_stderr(io.StringIO()))
        self.download = None
        self.batches = []
        self.fail_nft = False
        stack.enter_context(patch.object(loader.subprocess, "run", self.run_command))

    def run_command(self, cmd, **kwargs):
        self.assertTrue(kwargs["check"])
        if cmd[0] == "curl":
            if self.download is None:
                raise subprocess.CalledProcessError(28, cmd)
            Path(cmd[cmd.index("-o")+1]).write_text(self.download)
        elif cmd[1] == "list":
            self.assertEqual(cmd, [loader.NFT, "list", "table", "inet", "avari_cascade"])
        else:
            self.assertEqual(cmd, [loader.NFT, "-f", "-"])
            if self.fail_nft:
                raise subprocess.CalledProcessError(1, cmd)
            self.batches.append(kwargs["input"])

    def test_service_can_run_more_than_once(self):
        files = {}
        with patch.object(renderer, "write", lambda _, path, text, mode: files.update({Path(path).name: text})):
            renderer.render_split_loader("entry")
        self.assertEqual(files["avari-ru-list-load"], Path(loader.__file__).read_text())
        unit = files["avari-ru-list.service"]
        self.assertIn("Type=oneshot", unit)
        self.assertIn("RemainAfterExit=no", unit)
        self.assertNotIn("RemainAfterExit=yes", unit)
        timer = files["avari-ru-list.timer"]
        for line in ("Unit=avari-ru-list.service", "OnCalendar=*-*-* 04:17:00",
                     "Persistent=true", "RandomizedDelaySec=600"):
            self.assertIn(line, timer)

    def test_two_updates_each_a_single_transaction(self):
        loader.ENV.write_text('EXTRA_RU_NETS="192.0.2.1 192.0.2.2"\nEXTRA_FOREIGN_NETS="192.0.2.3"\n')
        for n in (1, 2):
            self.download = zone(n)
            loader.main()
            self.assertEqual(len(self.batches), n)
            self.assertEqual(loader.ZONE.read_text(), self.download)
            batch = self.batches[-1]
            self.assertEqual(batch.count("flush set"), 3)
            self.assertIn(f"10.{n}.3.231/32", batch)
            self.assertIn("192.0.2.1/32, 192.0.2.2/32", batch)
            self.assertIn("192.0.2.3/32", batch)
        self.assertEqual(self.log.getvalue().count("source=ipdeny networks=1000 result=ok"), 2)

    def test_corruption_and_timeout_prefer_last_good(self):
        loader.ZONE.write_text(zone(2))
        loader.FALLBACK.write_text(zone(3))
        for bad in (None, zone(1)+"0.0.0.0/0", zone(1)+"::/0", zone(1)+"10.1.1.1/24",
                    zone(1)+"bad", "10.1.1.1/32\n"*1000, "10.1.1.1/32"):
            self.download = bad
            loader.main()
            self.assertIn("10.2.0.0/32", self.batches[-1])
            self.assertEqual(loader.ZONE.read_text(), zone(2))
        self.assertIn("source=local networks=1000 result=fallback", self.log.getvalue())

    def test_boot_fallback(self):
        loader.main()
        self.assertEqual(self.batches, [])
        self.assertIn("degraded-no-valid-zone", self.log.getvalue())
        loader.FALLBACK.write_text(Path(__file__).with_name("assets").joinpath("ru.zone").read_text())
        loader.main()
        self.assertTrue(loader.valid_zone(loader.ZONE))
        self.assertIn("source=bundled", self.log.getvalue())

    def test_failed_apply_preserves_cache(self):
        loader.ZONE.write_text(zone(2))
        self.download = zone(1)
        self.fail_nft = True
        with self.assertRaises(SystemExit):
            loader.main()
        self.assertIn("result=failed", self.log.getvalue())
        self.assertEqual(loader.ZONE.read_text(), zone(2))
        self.assertEqual(self.batches, [])

    def test_invalid_override_preserves_all_sets(self):
        self.download = zone(1)
        for override in ("0.0.0.0/0", "::/0", "bogus"):
            loader.ENV.write_text(f'EXTRA_FOREIGN_NETS="{override}"')
            with self.assertRaises(SystemExit):
                loader.main()
            self.assertEqual(self.batches, [])
            self.assertFalse(loader.ZONE.exists())


if __name__ == "__main__":
    unittest.main()
