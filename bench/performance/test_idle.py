"""A partial fall in RSS during a process-wide sweep is not a final sample."""
import unittest
from unittest.mock import patch

import verify_project_idle as idle


class IdleTests(unittest.TestCase):
    def test_waits_for_the_end_of_page_reclamation(self):
        active = dict(gcCycles=10, rssBytes=1000, project={"idleSeconds": 15})
        draining = dict(gcCycles=11, liveBytes=200, rssBytes=440, project=None, reclaiming=True)
        complete = dict(gcCycles=12, liveBytes=10, rssBytes=60, project=None, reclaiming=False)
        with patch.object(idle, "sample", side_effect=[draining, complete]), \
                patch.object(idle.time, "sleep"), \
                patch.object(idle.time, "monotonic", side_effect=[0, 0, 15, 15, 17]):
            observation = idle.idle_interval(None, active, 10)
        self.assertEqual(observation["liveBytes"], 10)
        self.assertEqual(observation["expiredSeconds"], 15)
        self.assertEqual(observation["reclaimedSeconds"], 17)

    def test_does_not_waive_the_idle_deadline(self):
        active = dict(gcCycles=1, rssBytes=1000, project={"idleSeconds": 15})
        sample = dict(gcCycles=2, liveBytes=1, rssBytes=30, project=None, reclaiming=True)
        with patch.object(idle, "sample", return_value=sample), \
                patch.object(idle.time, "sleep"), \
                patch.object(idle.time, "monotonic", side_effect=[0, 0, 15, 26]):
            with self.assertRaisesRegex(ValueError, "deadline"):
                idle.idle_interval(None, active, 10)


if __name__ == "__main__":
    unittest.main()
