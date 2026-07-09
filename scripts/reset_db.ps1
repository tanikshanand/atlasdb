# reset_db.ps1
# Wipes the local database directory to initialize a fresh setup

$dataDir = "./data"
if (Test-Path $dataDir) {
    Write-Host "Wiping database directory: $dataDir..." -ForegroundColor Yellow
    Remove-Item -Path $dataDir -Recurse -Force
}
New-Item -ItemType Directory -Path $dataDir -Force | Out-Null
Write-Host "Database directory reset successfully." -ForegroundColor Green
