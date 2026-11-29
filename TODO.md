# EV_PNC_infra-modules — Active TODO Checklist

- [x] Consolidate `packaging/` (`M-02`), `CLAUDE.md`, `.github/CODEOWNERS`, and `setup-repos.sh` onto `main`.
- [x] Enforce compile/runtime artifact hygiene in both `.gitignore` and `auditor/audit.py`.
- [x] Author reusable Terraform modules (`terraform/modules/*`) and Helm library chart (`helm/library/ev-pnc-common`).
- [x] Add SHA-pinned reusable CI workflows for Java 26, Go, and Python services.
- [ ] Wire live provider backend plugins in `EV_PNC_infra` and `EV_PnC_Consent_infra` after `P1-02` sign-off.
