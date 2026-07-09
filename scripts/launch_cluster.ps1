# launch_cluster.ps1
# Compiles AtlasDB and launches three nodes locally in the background

$goPath = Get-Command go -ErrorAction SilentlyContinue
if ($null -eq $goPath) {
    Write-Host "Go compiler not found on the host system." -ForegroundColor Yellow
    Write-Host "Please start the cluster using Docker Compose:" -ForegroundColor Cyan
    Write-Host "  docker compose up --build -d" -ForegroundColor Green
    Exit
}

# Compile binary
Write-Host "Compiling AtlasDB binary..." -ForegroundColor Cyan
New-Item -ItemType Directory -Path "./bin" -Force | Out-Null
go build -o ./bin/atlasdb.exe ./cmd/atlasdb

if (-not (Test-Path "./bin/atlasdb.exe")) {
    Write-Host "Failed to compile AtlasDB binary." -ForegroundColor Red
    Exit
}

# Create distinct directories
New-Item -ItemType Directory -Path "./data/node1" -Force | Out-Null
New-Item -ItemType Directory -Path "./data/node2" -Force | Out-Null
New-Item -ItemType Directory -Path "./data/node3" -Force | Out-Null

# Start nodes
Write-Host "Launching Node 1 (Port 8080/9091)..." -ForegroundColor Green
Start-Process -FilePath "./bin/atlasdb.exe" -ArgumentList "start", "--config", "./configs/node1.yaml" -NoNewWindow

Write-Host "Launching Node 2 (Port 8081/9092)..." -ForegroundColor Green
Start-Process -FilePath "./bin/atlasdb.exe" -ArgumentList "start", "--config", "./configs/node2.yaml" -NoNewWindow

Write-Host "Launching Node 3 (Port 8082/9093)..." -ForegroundColor Green
Start-Process -FilePath "./bin/atlasdb.exe" -ArgumentList "start", "--config", "./configs/node3.yaml" -NoNewWindow

Write-Host "AtlasDB cluster launched successfully." -ForegroundColor Green
Write-Host "Connect to the cluster using: .\bin\atlasdb.exe sql" -ForegroundColor Cyan
