#!/usr/bin/env bash
# The security tests, by name.
#
#   bash test/security.sh
#
# `go test ./...` already runs these. This script names them, so the security
# part of the suite stays whole: a test that someone deletes or renames fails
# here with its name in the message. Add a line when a security test is added.
set -euo pipefail
cd "$(dirname "$0")/.."

# --list-only checks that the tests are still in the source and runs none of
# them. test/check.sh uses it, because `go test ./...` has just run them.
run_tests=1
if [ "${1:-}" = "--list-only" ]; then
  run_tests=0
fi

tests="
TestSecurityHeadersOnEveryAnswer
TestSignInPageHasNoInlineScript
TestCrossSitePostIsRefused
TestJsonBodyMustBeLabelledJson
TestBadBodyGivesAShortAnswer
TestPanelFilesNeedASession
TestWrongNamesFromOneAddressAreLimited
TestOneJSONValuePerRequest
TestUnknownNameAndWrongPasswordLookTheSame
TestSignInCookieIsSecureOverTLS
TestNewPasswordNeedsTwelveCharacters
TestRemoteHostBehindAProxy
TestDummyVerifyAlwaysSaysNo
TestPublicAddressNeedsAStoredPassword
TestRunKeepsTheConnectionStringOutOfTheArguments
TestValidateSSHConnection
TestSSHSecretsSealedOnDisk
TestKnownHostsAndFingerprintPins
TestPrivateKeyPermissionAndPassphrase
TestSOCKS5ProxyWorksAndClosesCleanly
TestTLSHostnamePreservedThroughTunnel
TestApplyToURIAddsProxyAndKeepsTLSHostname
TestSSHConnectionRunsThroughTunnelAndRedactsState
TestSSHConnectionNeverFallsBackToDirect
TestSSHNeedsMongoshVersionAndHostKey
TestRunUsesSSHTunnel
TestKubernetesManifestsPinImagesByDigest
TestKubernetesInitContainerDropsRootAndCapabilities
TestLiveGuardBlocksNodeEscapes
TestProbeKeepsTheConnectionStringOutOfTheArguments
TestConnectLineQuotesTheString
TestSavedPasswordsAreSealed
TestSealedPasswordsOpenAgain
TestAnotherKeyIsRefused
TestABackupUsesTheLiveKey
TestRootHandsTheKeyToTheConfigOwner
TestRootHandsTheConfigToItsOwner
TestOnlyRootChangesAnOwner
TestABackupFolderCarriesItsOwnKey
TestCopyKeyToWithNoKey
TestCsvCellsCannotStartAFormula
TestExcelFileKeepsZerosAndStopsFormulas
TestExcelWorkbookHoldsTextCells
TestTheVersionIsTheSameEverywhere
TestReleaseNotesKeepTheirOrder
TestSignInAttemptsAreLimited
TestLockedAccountIsUnlockedByTheAdministrator
TestOneAccountHasOneSession
TestAdminPasswordResetRevokesActiveSession
TestNoOneTurnsOffTheLastWorkingAdministrator
TestATurnedOffAccountCannotSignIn
TestNullJSONBodyIsRefused
TestLoginRejectsOverlongNameAndPassword
TestLoopbackOpsAddr
TestMetricsRequireBearerToken
TestOpsRoutesAreNotOnUIHandler
TestAuditChainValidTamperEditDeleteReorderAndKeyMismatch
TestForwardPayloadRedactsSecretsAndRowData
TestForwardingSettingsValidationSealingAndTestEndpoint
TestSyslogCertPathsRejectRelativeTraversalAndDirectories
TestForwardingSettingsRejectRelativeCertFile
TestEncryptedBackupRoundTrip
TestPortHolderNamesTheListeningProcess
TestCheckMongoshReportsMissingBinary
TestConfigRecoveryEntryJoinsAuditChain
"

# Every listed test must still be in the source. The list is read from the files
# themselves, so a test that is gone is named here and the step stops.
declared=$(grep -rhoE '^func (Test|Example)[A-Za-z0-9_]+' --include='*_test.go' cmd internal | sed 's/^func //')
missing=""
for name in $tests; do
  if ! printf '%s\n' "$declared" | grep -qx "$name"; then
    missing="$missing $name"
  fi
done
if [ -n "$missing" ]; then
  echo "FAILED: these security tests are not in the source any more:$missing"
  echo "put them back, or take the line out of test/security.sh on purpose"
  exit 1
fi
echo "ok: $(echo $tests | wc -w) security tests are in the source"

if [ "$run_tests" = "0" ]; then
  exit 0
fi

# Run them, and only them. A package with no name from the list passes empty.
pattern="^($(echo $tests | tr ' ' '|'))$"
go test ./cmd/... ./internal/... -run "$pattern" -count=1
