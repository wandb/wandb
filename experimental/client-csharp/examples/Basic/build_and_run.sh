#!/bin/bash

# Exit immediately if a command exits with a non-zero status.
set -e

# Move to the script's directory
cd "$(dirname "$0")"

# Run the example
echo "Running Basic example..."
dotnet run --project Basic.csproj

echo "Example completed."
