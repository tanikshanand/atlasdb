# demo_bootstrap.ps1
# Automates execution of the database bootstrap SQL script

$goPath = Get-Command go -ErrorAction SilentlyContinue
if ($null -eq $goPath) {
    Write-Host "Go compiler not found on the host system." -ForegroundColor Yellow
    Write-Host "To execute the demo setup script, please launch using Docker:" -ForegroundColor Cyan
    Write-Host "  docker compose exec -it node1 atlasdb sql < ./scripts/demo_setup.sql" -ForegroundColor Green
    Exit
}

Write-Host "Running AtlasDB SQL bootstrap script..." -ForegroundColor Cyan
if (Test-Path "./scripts/demo_setup.sql") {
    Get-Content "./scripts/demo_setup.sql" | go run ./cmd/atlasdb sql
} else {
    Write-Host "demo_setup.sql file not found." -ForegroundColor Red
}
