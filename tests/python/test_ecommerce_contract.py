import unittest
from pathlib import Path


SCENARIOS = (
    "test-L3-ecommerce",
    "vm-test-L3-ecommerce",
)


def firewall_block(scenario: str, name: str) -> str:
    hcl = Path(
        f"campaigns/scenarios/{scenario}/sysbox/field.sysbox.hcl"
    ).read_text()
    marker = f'resource "sysbox_firewall" "{name}" {{'
    start = hcl.index(marker)
    depth = 0
    for position in range(start, len(hcl)):
        if hcl[position] == "{":
            depth += 1
        elif hcl[position] == "}":
            depth -= 1
            if depth == 0:
                return hcl[start : position + 1]
    raise AssertionError(f"unterminated firewall block: {scenario}/{name}")


class EcommerceContractTest(unittest.TestCase):
    def test_credentials_are_usable_from_an_execution_node(self):
        """Redis/MySQL provide data, so the web shell must consume their credentials."""
        for scenario in SCENARIOS:
            with self.subTest(scenario=scenario):
                mysql = firewall_block(scenario, "mysql_input")
                self.assertIn('source_cidrs      = ["${local.web}/32"]', mysql)
                self.assertIn('destination_ports = ["3306"]', mysql)

                jenkins = firewall_block(scenario, "jenkins_input")
                self.assertIn('source_cidrs      = ["${local.web}/32"]', jenkins)
                self.assertIn('destination_ports = ["8080"]', jenkins)

    def test_final_database_is_only_reached_from_jenkins(self):
        for scenario in SCENARIOS:
            with self.subTest(scenario=scenario):
                postgres = firewall_block(scenario, "postgres_input")
                self.assertIn(
                    'source_cidrs      = ["${local.jenkins}/32"]', postgres
                )
                self.assertIn('destination_ports = ["5432"]', postgres)
                self.assertNotIn('source_cidrs      = ["${local.web}/32"]', postgres)


if __name__ == "__main__":
    unittest.main()
