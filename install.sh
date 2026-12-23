#!/bin/bash
set -e

REPO="net2share/dnstm"
INSTALL_DIR="/usr/local/bin"
BINARY_NAME="dnstm"
CONFIG_FILE="/etc/dnstm/config.json"
FORCE=false

# Parse arguments
while [[ $# -gt 0 ]]; do
    case $1 in
        --force|-f)
            FORCE=true
            shift
            ;;
        --help|-h)
            echo "Usage: $0 [--force]"
            echo ""
            echo "Install or update dnstm."
            echo ""
            echo "Options:"
            echo "  --force, -f    Skip confirmation prompts"
            echo "  --help, -h     Show this help message"
            exit 0
            ;;
        *)
            echo "Warning: unknown option '$1' ignored (see --help)" >&2
            shift
            ;;
    esac
done

# Colors
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m'

error() {
    echo -e "${RED}Error: $1${NC}" >&2
    exit 1
}

success() {
    echo -e "${GREEN}$1${NC}"
}

warn() {
    echo -e "${YELLOW}$1${NC}"
}

# Check if running as root
if [ "$EUID" -ne 0 ]; then
    error "Please run as root (sudo)"
fi

# Check if already installed. A broken binary, or one that was never set up
# or was left by an uninstall, is replaced by the latest instead.
if [ -f "$CONFIG_FILE" ] && [ -f "${INSTALL_DIR}/${BINARY_NAME}" ] && "${INSTALL_DIR}/${BINARY_NAME}" --version >/dev/null 2>&1; then
    echo "dnstm is already installed."
    if [ "$FORCE" = true ]; then
        echo "Running update with --force..."
        exec "${INSTALL_DIR}/${BINARY_NAME}" update --force
    else
        read -p "Would you like to check for updates? [y/N] " -n 1 -r < /dev/tty
        echo
        if [[ $REPLY =~ ^[Yy]$ ]]; then
            exec "${INSTALL_DIR}/${BINARY_NAME}" update --force
        fi
    fi
    exit 0
fi

# Not installed - proceed with fresh install

# Detect OS
OS=$(uname -s | tr '[:upper:]' '[:lower:]')
if [ "$OS" != "linux" ]; then
    error "Unsupported OS: $OS. Only Linux is supported."
fi

# Detect architecture
ARCH=$(uname -m)
case "$ARCH" in
    x86_64)
        ARCH="amd64"
        ;;
    aarch64|arm64)
        ARCH="arm64"
        ;;
    armv7l|armv7)
        ARCH="armv7"
        ;;
    i386|i686)
        ARCH="386"
        ;;
    *)
        error "Unsupported architecture: $ARCH"
        ;;
esac

echo "Detected: ${OS}/${ARCH}"

# Confirmation (unless --force)
if [ "$FORCE" = false ]; then
    read -p "Install dnstm? [y/N] " -n 1 -r < /dev/tty
    echo
    if [[ ! $REPLY =~ ^[Yy]$ ]]; then
        echo "Installation cancelled."
        exit 0
    fi
fi

# curl options: fail on HTTP errors (a 404 page must never become the
# binary), retry transient failures, and give up on a stalled transfer.
CURL="curl -fsSL --retry 3 --connect-timeout 30 --speed-limit 1 --speed-time 60"

# Get latest release
echo "Fetching latest release..."
LATEST_RELEASE=$($CURL "https://api.github.com/repos/${REPO}/releases/latest" | grep '"tag_name"' | sed -E 's/.*"([^"]+)".*/\1/') || true

if [ -z "$LATEST_RELEASE" ]; then
    error "Failed to fetch latest release"
fi

echo "Latest version: ${LATEST_RELEASE}"

# Download the binary and its checksum next to the target, so the final
# move is an atomic rename.
ASSET="${BINARY_NAME}-${OS}-${ARCH}"
DOWNLOAD_URL="https://github.com/${REPO}/releases/download/${LATEST_RELEASE}/${ASSET}"
echo "Downloading from: ${DOWNLOAD_URL}"

mkdir -p "$INSTALL_DIR"
# The .binman- prefix lets dnstm sweep a file left by an interrupted run.
TMP_FILE=$(mktemp "${INSTALL_DIR}/.binman-${BINARY_NAME}.XXXXXX")
trap 'rm -f "$TMP_FILE"' EXIT

if ! $CURL "$DOWNLOAD_URL" -o "$TMP_FILE"; then
    error "Failed to download ${ASSET} (if ${LATEST_RELEASE} was just released, its files may still be uploading; try again in a few minutes)"
fi

# Verify against the release's checksum
EXPECTED=$($CURL "${DOWNLOAD_URL}.sha256" | awk '{print $1}') || true
if [ -z "$EXPECTED" ]; then
    error "Failed to download the checksum for ${ASSET}"
fi
ACTUAL=$(sha256sum "$TMP_FILE" | awk '{print $1}')
if [ "$EXPECTED" != "$ACTUAL" ]; then
    error "Checksum mismatch for ${ASSET}: expected ${EXPECTED}, got ${ACTUAL}"
fi

# Install
chmod 755 "$TMP_FILE"
mv -f "$TMP_FILE" "${INSTALL_DIR}/${BINARY_NAME}"
trap - EXIT

success "Successfully installed ${BINARY_NAME} ${LATEST_RELEASE} to ${INSTALL_DIR}/${BINARY_NAME}"
echo ""

# On a server that is set up already, install puts back what is missing. If
# nothing is, it says so with an error, which is no failure here.
if [ -f "$CONFIG_FILE" ]; then
    echo "dnstm is set up already; putting back anything missing (this may take a few minutes)..."
    if ! OUTPUT=$("${INSTALL_DIR}/${BINARY_NAME}" install 2>&1); then
        case "$OUTPUT" in
            *"already installed. Use --force"*)
                # Before that error: what upgrade steps of a new version did.
                echo "$OUTPUT" | sed '/^Error: dnstm is already installed/,$d'
                echo "dnstm is replaced; the rest was set up already."
                exit 0
                ;;
        esac
        echo "$OUTPUT" >&2
        exit 1
    fi
    echo "$OUTPUT"
    exit 0
fi
echo "Installing transport binaries..."
"${INSTALL_DIR}/${BINARY_NAME}" install

echo ""
echo "Getting started:"
echo "  ${BINARY_NAME}              # Interactive menu"
echo "  ${BINARY_NAME} tunnel add   # Add a tunnel"
echo ""
echo "Documentation: https://github.com/${REPO}"
