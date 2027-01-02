#!/bin/bash

red='\033[0;31m'
green='\033[0;32m'
blue='\033[0;34m'
yellow='\033[0;33m'
plain='\033[0m'

xui_folder="${XUI_MAIN_FOLDER:=/usr/local/still-ui}"
xui_service="${XUI_SERVICE:=/etc/systemd/system}"

# Don't edit this config
b_source="${BASH_SOURCE[0]}"
while [ -h "$b_source" ]; do
    b_dir="$(cd -P "$(dirname "$b_source")" > /dev/null 2>&1 && pwd || pwd -P)"
    b_source="$(readlink "$b_source")"
    [[ $b_source != /* ]] && b_source="$b_dir/$b_source"
done
cur_dir="$(cd -P "$(dirname "$b_source")" > /dev/null 2>&1 && pwd || pwd -P)"
script_name=$(basename "$0")

# Check command exist function
_command_exists() {
    type "$1" &> /dev/null
}

# Fail, log and exit script function
_fail() {
    local msg=${1}
    echo -e "${red}${msg}${plain}"
    exit 2
}

# Records this run's outcome for the panel's web updater to poll, since it
# launches this script detached and has no other way to learn whether it
# finished. Written to a fixed path outside XUI_MAIN_FOLDER so it survives
# the update regardless of what happens to that folder. The EXIT trap below
# covers every exit path in this file, including the bare `exit 1`/`exit 2`
# calls that don't go through _fail.
xui_update_run_id="${XUI_UPDATE_RUN_ID:-0}"
[[ "${xui_update_run_id}" =~ ^[0-9]+$ ]] || xui_update_run_id="0"
xui_update_status_file="${XUI_UPDATE_STATUS_FILE:-/etc/still-ui/update-status.json}"

_write_update_status() {
    local state="$1"
    local exit_code="$2"
    local status_dir
    status_dir="$(dirname "${xui_update_status_file}")"
    mkdir -p "${status_dir}" > /dev/null 2>&1
    local tmp_file="${xui_update_status_file}.tmp.$$"
    printf '{"runId":"%s","state":"%s","exitCode":%s,"finishedAt":%s}\n' \
        "${xui_update_run_id}" "${state}" "${exit_code}" "$(date +%s)" > "${tmp_file}" 2> /dev/null
    mv -f "${tmp_file}" "${xui_update_status_file}" > /dev/null 2>&1
}

# Set by update_x-ui once the running panel is stopped / its files are being
# replaced; any non-zero exit after that puts the previous install back and
# starts the panel again (see _update_restore_and_start).
update_stopped=0
update_rollback_files=0
update_backup_dir=""
update_stage_dir=""
xui_rc_temp=""
xui_script_temp=""
update_backup_paths=()

_report_update_exit() {
    local code=$?
    if [[ "${code}" -ne 0 ]]; then
        _update_restore_and_start
    fi
    [[ -z "${xui_rc_temp:-}" ]] || rm -f -- "${xui_rc_temp}"
    [[ -z "${xui_script_temp:-}" ]] || rm -f -- "${xui_script_temp}"
    [[ -z "${update_stage_dir:-}" ]] || rm -rf -- "${update_stage_dir}"
    [[ -n "${update_backup_dir}" ]] && rm -rf "${update_backup_dir}"
    if [[ "${code}" -eq 0 ]]; then
        _write_update_status "success" "0"
    else
        _write_update_status "failed" "${code}"
    fi
}

# Undoes a failed update after the panel was stopped: the replaced files come
# back from the backup while the database is not yet migrated, the service
# unit or init script comes back if the new one is missing, and the panel is
# started again. Never exits, so it is safe inside the EXIT trap.
_update_restore_and_start() {
    [[ "${update_stopped}" == "1" ]] || return 0
    local p unit
    if [[ "${update_rollback_files}" == "1" && -n "${update_backup_dir}" && -n "${xui_folder}" ]]; then
        echo -e "${yellow}Update failed, restoring the previous still-ui version...${plain}"
        for p in "${update_backup_paths[@]}"; do
            rm -rf "${xui_folder:?}/${p}"
            if [[ -e "${update_backup_dir}/files/${p}" || -L "${update_backup_dir}/files/${p}" ]]; then
                mkdir -p "$(dirname "${xui_folder}/${p}")"
                cp -a "${update_backup_dir}/files/${p}" "${xui_folder}/${p}"
            fi
        done
        [[ -s "${update_backup_dir}/still-ui.cli" ]] && cp -a "${update_backup_dir}/still-ui.cli" /usr/bin/still-ui
    fi
    if [[ $release == "alpine" ]]; then
        unit="/etc/init.d/still-ui"
    else
        unit="${xui_service}/still-ui.service"
    fi
    if [[ -n "${update_backup_dir}" && -s "${update_backup_dir}/service-unit" ]] &&
        [[ "${update_rollback_files}" == "1" || ! -s "${unit}" ]]; then
        cp -a "${update_backup_dir}/service-unit" "${unit}"
    fi
    echo -e "${yellow}Starting still-ui again...${plain}"
    if [[ $release == "alpine" ]]; then
        rc-update add still-ui > /dev/null 2>&1
        rc-service still-ui start > /dev/null 2>&1
    else
        systemctl daemon-reload > /dev/null 2>&1
        systemctl enable still-ui > /dev/null 2>&1
        systemctl start still-ui > /dev/null 2>&1
    fi
}

# Extracts the release archive into a scratch folder and checks it carries
# what the update installs, before anything of the running panel is touched.
_stage_update_archive() {
    local archive="$1" f
    if ! tar -xzf "${archive}" -C "${update_stage_dir}" > /dev/null 2>&1; then
        rm -f "${archive}"
        _fail "ERROR: Failed to extract the still-ui release archive; the running panel was not touched, try the update again"
    fi
    if [[ -L "${update_stage_dir}/still-ui" || ! -d "${update_stage_dir}/still-ui" ]]; then
        _fail "ERROR: Expected a real still-ui directory; the running panel was not touched"
    fi
    for f in x-ui x-ui.sh; do
        is_nonempty_regular_file "${update_stage_dir}/still-ui/${f}" ||
            _fail "ERROR: Expected a nonempty regular ${f} file; the running panel was not touched"
    done
    # The service unit comes from the archive too (never from the repository).
    case "${release}" in
        alpine) f=x-ui.rc ;;
        ubuntu | debian | armbian) f=x-ui.service.debian ;;
        arch | manjaro | parch) f=x-ui.service.arch ;;
        *) f=x-ui.service.rhel ;;
    esac
    if [[ "$release" != alpine && ( -e "${update_stage_dir}/still-ui/still-ui.service" || -L "${update_stage_dir}/still-ui/still-ui.service" ) ]]; then
        f=still-ui.service
    fi
    if ! is_nonempty_regular_file "${update_stage_dir}/still-ui/${f}"; then
        _fail "ERROR: The still-ui release archive has no valid ${f}; the running panel was not touched"
    fi
    rm -f "${archive}"
}

# _verify_update_checksum ARCHIVE SIDECAR_URL: every still-ui release
# publishes <asset>.sha256 next to each archive. The update stops unless that
# file downloads and matches: a missing sidecar (HTTP 404), a failed download
# or a mismatch all abort it (and remove the archive) before the running
# panel is touched.
_verify_update_checksum() {
    local archive="$1" url="$2" code expected actual curl_rc=0
    rm -f "${archive}.sha256"
    code=$("${curl_cmd[@]}" -sL --retry 3 --retry-delay 3 --connect-timeout 15 --max-time 60 -o "${archive}.sha256" -w '%{http_code}' "${url}" 2> /dev/null) || curl_rc=$?
    if [[ "${code}" != "200" || "$curl_rc" != 0 ]]; then
        rm -f "${archive}.sha256" "${archive}"
        if [[ "${code}" == "404" && "$curl_rc" == 0 ]]; then
            _fail "ERROR: No checksum is published for $(basename "${archive}") (${url}: HTTP 404); refusing to install an unverified archive"
        fi
        _fail "ERROR: Failed to download the checksum for $(basename "${archive}") (HTTP ${code}, curl exit ${curl_rc}); refusing to install an unverified archive"
    fi
    expected=$(awk 'NR == 1 {print $1}' "${archive}.sha256")
    actual=$(sha256sum "${archive}" | awk '{print $1}')
    rm -f "${archive}.sha256"
    if [[ ! "${expected}" =~ ^[0-9a-f]{64}$ || "${expected}" != "${actual}" ]]; then
        rm -f "${archive}"
        _fail "ERROR: Checksum mismatch for $(basename "${archive}"): expected ${expected:-<none>}, got ${actual}"
    fi
    echo -e "${green}Checksum verified: ${actual}${plain}"
}

# _check_update_tag TAG: the release update.sh is asked to install
# (XUI_UPDATE_TAG). Empty means the latest release. still-ui publishes no
# rolling dev build, and anything but a release tag is refused.
_check_update_tag() {
    if [[ "$1" == "dev-latest" || "$1" == "dev" ]]; then
        _fail "ERROR: still-ui publishes no dev build; update to the latest release instead (turn the dev channel off)"
    fi
    if [[ -n "$1" && ! "$1" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]]; then
        _fail "ERROR: XUI_UPDATE_TAG=$1 is not a release tag (vX.Y.Z)"
    fi
    return 0
}

# Copies every file the update removes or overwrites, so a failure after the
# stop can put the previous version back.
_backup_current_install() {
    local p
    update_backup_paths=(x-ui x-ui.sh x-ui.rc still-ui.service x-ui.service.debian x-ui.service.arch x-ui.service.rhel
        "bin/xray-linux-$(arch)" bin/xray-linux-arm32 "bin/mtg-linux-$(arch)" bin/mtg-linux-arm
        bin/README.md bin/LICENSE bin/tuic-server bin/tuic)
    update_backup_dir="$(mktemp -d "${xui_folder%/*}/.still-ui-backup.XXXXXX")" ||
        _fail "ERROR: Cannot create a backup folder next to ${xui_folder}; the running panel was not touched"
    for p in "${update_backup_paths[@]}"; do
        [[ -e "${xui_folder}/${p}" || -L "${xui_folder}/${p}" ]] || continue
        mkdir -p "$(dirname "${update_backup_dir}/files/${p}")" &&
            cp -a "${xui_folder}/${p}" "${update_backup_dir}/files/${p}" ||
            _fail "ERROR: Cannot back up ${xui_folder}/${p} (disk full?); the running panel was not touched"
    done
    if [[ -e /usr/bin/still-ui ]]; then
        cp -a /usr/bin/still-ui "${update_backup_dir}/still-ui.cli" ||
            _fail "ERROR: Cannot back up /usr/bin/still-ui; the running panel was not touched"
    fi
    if [[ $release == "alpine" ]]; then
        cp -a /etc/init.d/still-ui "${update_backup_dir}/service-unit"
    else
        cp -a "${xui_service}/still-ui.service" "${update_backup_dir}/service-unit"
    fi || _fail "ERROR: Cannot back up the still-ui service unit; the running panel was not touched"
}
trap _report_update_exit EXIT
trap 'exit 143' TERM
trap 'exit 130' INT

# check root
[[ $EUID -ne 0 ]] && _fail "FATAL ERROR: Please run this script with root privilege."

if _command_exists curl; then
    curl_bin=$(which curl)
else
    _fail "ERROR: Command 'curl' not found."
fi

# Check OS and set release variable
if [[ -f /etc/os-release ]]; then
    source /etc/os-release
    release=$ID
elif [[ -f /usr/lib/os-release ]]; then
    source /usr/lib/os-release
    release=$ID
else
    _fail "Failed to check the system OS, please contact the author!"
fi
echo "The OS release is: $release"

arch() {
    case "$(uname -m)" in
        x86_64 | x64 | amd64) echo 'amd64' ;;
        i*86 | x86) echo '386' ;;
        armv8* | armv8 | arm64 | aarch64) echo 'arm64' ;;
        armv7* | armv7 | arm) echo 'armv7' ;;
        armv6* | armv6) echo 'armv6' ;;
        armv5* | armv5) echo 'armv5' ;;
        s390x) echo 's390x' ;;
        *) echo -e "${red}Unsupported CPU architecture!${plain}" && rm -f "${cur_dir}/${script_name}" > /dev/null 2>&1 && exit 2 ;;
    esac
}

echo "Arch: $(arch)"

gen_random_string() {
    local length="$1"
    openssl rand -base64 $((length * 2)) \
        | tr -dc 'a-zA-Z0-9' \
        | head -c "$length"
}

xui_env_file_path() {
    case "${release}" in
        ubuntu | debian | armbian)
            echo "/etc/default/still-ui"
            ;;
        arch | manjaro | parch | alpine)
            echo "/etc/conf.d/still-ui"
            ;;
        *)
            echo "/etc/sysconfig/still-ui"
            ;;
    esac
}

load_xui_env() {
    local env_file
    env_file="$(xui_env_file_path)"
    if [[ -r "$env_file" ]]; then
        set -a
        # shellcheck disable=SC1090
        source "$env_file"
        set +a
    fi
}

# Resolve the existing parent and reject relative paths and the filesystem root.
normalize_xui_folder() {
    local folder="$1" parent name resolved
    while [[ "$folder" == */ && "$folder" != "/" ]]; do folder="${folder%/}"; done
    [[ "$folder" == /* && "$folder" != "/" ]] || return 1
    name="${folder##*/}"
    [[ "$name" != "." && "$name" != ".." ]] || return 1
    parent="${folder%/*}"
    parent="$(cd -- "${parent:-/}" && pwd -P)" || return 1
    folder="${parent%/}/${name}"
    if [[ -d "$folder" ]]; then
        resolved="$(cd -- "$folder" && pwd -P)" || return 1
        [[ "$resolved" != "/" ]] || return 1
    fi
    printf '%s\n' "$folder"
}

is_nonempty_regular_file() {
    [[ ! -L "$1" && -f "$1" && -s "$1" ]]
}

prepare_update_environment() {
    load_xui_env
    xui_folder="$(normalize_xui_folder "${XUI_MAIN_FOLDER-$xui_folder}")" || _fail "ERROR: Invalid XUI_MAIN_FOLDER."
    # GitHub downloads use the panel egress bridge; IP lookups use plain curl.
    curl_cmd=("${curl_bin}")
    [[ -z "${XUI_UPDATE_PROXY:-}" ]] || curl_cmd+=(--proxy "${XUI_UPDATE_PROXY}")
}

install_base() {
    echo -e "${green}Updating and install dependency packages...${plain}"
    case "${release}" in
        ubuntu | debian | armbian)
            apt-get update > /dev/null 2>&1 && apt-get install -y -q curl tar tzdata socat openssl > /dev/null 2>&1 &&
                apt-get install -y -q --no-install-recommends cron > /dev/null 2>&1
            ;;
        fedora | amzn | virtuozzo | rhel | almalinux | rocky | ol)
            dnf makecache -y > /dev/null 2>&1 && dnf install -y -q cronie curl tar tzdata socat openssl > /dev/null 2>&1
            ;;
        centos)
            if [[ "${VERSION_ID}" =~ ^7 ]]; then
                yum makecache -y > /dev/null 2>&1 && yum install -y -q cronie curl tar tzdata socat openssl > /dev/null 2>&1
            else
                dnf makecache -y > /dev/null 2>&1 && dnf install -y -q cronie curl tar tzdata socat openssl > /dev/null 2>&1
            fi
            ;;
        arch | manjaro | parch)
            pacman -Sy --noconfirm cronie curl tar tzdata socat openssl > /dev/null 2>&1
            ;;
        opensuse-tumbleweed | opensuse-leap)
            zypper refresh > /dev/null 2>&1 && zypper -q install -y cron curl tar timezone socat openssl > /dev/null 2>&1
            ;;
        alpine)
            apk update > /dev/null 2>&1 && apk add dcron curl tar tzdata socat openssl > /dev/null 2>&1
            ;;
        *)
            apt-get update > /dev/null 2>&1 && apt install -y -q cron curl tar tzdata socat openssl > /dev/null 2>&1
            ;;
    esac
}

config_after_update() {
    local panel_needs_restart=0

    echo -e "${yellow}still-ui settings:${plain}"
    "${xui_folder}/x-ui" setting -show

    # Properly detect empty cert by checking if cert: line exists and has content after it
    local existing_cert=$("${xui_folder}/x-ui" setting -getCert 2> /dev/null | grep 'cert:' | awk -F': ' '{print $2}' | tr -d '[:space:]')
    local settings existing_webBasePath
    if ! settings=$("${xui_folder}/x-ui" setting -show) ||
        ! existing_webBasePath=$(printf '%s\n' "$settings" | awk '
            /^get .* failed, error info:/ { failed = 1 }
            /^hasDefaultCredential: (true|false)$/ { credentials++ }
            /^port: [0-9]+$/ { ports++ }
            /^webBasePath:/ { paths++; sub(/^webBasePath: ?/, ""); path = $0 }
            END {
                if (failed || credentials != 1 || ports != 1 || paths != 1 || (path != "" && path !~ /^\//)) exit 1
                print path
            }'); then
        echo -e "${red}Unable to read webBasePath; leaving existing settings unchanged.${plain}" >&2
        return 1
    fi
    existing_webBasePath=${existing_webBasePath#/}
    local existing_port=$(printf '%s\n' "$settings" | awk '/^port: / {print $2}')

    # Get server IP
    local URL_lists=(
        "https://api4.ipify.org"
        "https://ipv4.icanhazip.com"
        "https://v4.api.ipinfo.io/ip"
        "https://ipv4.myexternalip.com/raw"
        "https://4.ident.me"
        "https://check-host.net/ip"
    )
    local server_ip=""
    for ip_address in "${URL_lists[@]}"; do
        local response=$(curl -s -w "\n%{http_code}" --max-time 3 "${ip_address}" 2> /dev/null)
        local http_code=$(echo "$response" | tail -n1)
        local ip_result=$(echo "$response" | sed '$d' | tr -d '[:space:]"')
        if [[ "${http_code}" == "200" && "${ip_result}" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
            server_ip="${ip_result}"
            break
        fi
    done

    # Only used to print the access URL; never prompt, the web updater has no TTY.
    if [[ -z "$server_ip" ]]; then
        server_ip=$(hostname -I 2> /dev/null | awk '{print $1}')
        server_ip="${server_ip:-<server-ip>}"
    fi

    # Only an unset or default root path needs initialization.
    if [[ -z "$existing_webBasePath" ]]; then
        echo -e "${yellow}WebBasePath is missing or set to root. Generating a new one...${plain}"
        local config_webBasePath=$(gen_random_string 18)
        "${xui_folder}/x-ui" setting -webBasePath "${config_webBasePath}"
        existing_webBasePath="${config_webBasePath}"
        panel_needs_restart=1
        echo -e "${green}New WebBasePath: ${config_webBasePath}${plain}"
    fi

    # An update only updates the panel: TLS stays exactly as configured. Set it up
    # explicitly from the x-ui menu (SSL Certificate Management).
    local access_scheme="http" access_host="${server_ip}"
    if [[ -n "$existing_cert" ]]; then
        access_scheme="https"
        access_host=$(basename "$(dirname "$existing_cert")")
    fi
    echo ""
    echo -e "${green}═══════════════════════════════════════════${plain}"
    echo -e "${green}     Panel Access Information              ${plain}"
    echo -e "${green}═══════════════════════════════════════════${plain}"
    echo -e "${green}Access URL: ${access_scheme}://${access_host}:${existing_port}/${existing_webBasePath}${plain}"
    echo -e "${green}═══════════════════════════════════════════${plain}"
    if [[ -z "$existing_cert" ]]; then
        echo -e "${yellow}No SSL certificate is configured; the panel is served over HTTP.${plain}"
        echo -e "${yellow}Run 'still-ui' and choose SSL Certificate Management to set one up.${plain}"
    fi

    if [[ "$panel_needs_restart" -eq 1 ]]; then
        echo -e "${yellow}Restarting panel to apply the new web base path...${plain}"
        systemctl restart still-ui 2> /dev/null || rc-service still-ui restart 2> /dev/null
    fi
}

# Delegate only to releases that can honor and persist the administrator's choice.
setup_fail2ban() {
    if [[ ! -x /usr/bin/still-ui ]] || ! grep -Fq 'setup_fail2ban_for_lifecycle()' /usr/bin/still-ui; then
        echo -e "${yellow}This release does not support the persistent IP Limit setup policy. Skipping automatic setup.${plain}"
        return 0
    fi
    if ! /usr/bin/still-ui setup-fail2ban update; then
        echo -e "${yellow}Fail2ban setup did not finish. Use the IP Limit menu to check its configuration.${plain}"
    fi
    return 0
}

# The hourly IP certificate job runs its own copy of the helpers in /usr/bin/x-ui.
refresh_ip_ssl_job() {
    [[ -f /root/cert/ip/.xui-ip-ssl/renew-v1 ]] || return 0
    grep -Fq 'ip_ssl_refresh_runner()' /usr/bin/x-ui || return 0
    echo -e "${green}Refreshing IP certificate renewal job...${plain}"
    if ! /usr/bin/x-ui refresh-ip-ssl-job; then
        echo -e "${yellow}The IP certificate renewal job could not be refreshed. Issue the certificate again from the SSL menu.${plain}"
    fi
    return 0
}

# The hardened unit makes /usr, /boot, /efi and /etc read-only. The panel's own
# updater is expected to escape that sandbox by running this script through a
# transient systemd-run unit; when systemd-run is unavailable it starts this
# script as a plain child instead, and that child inherits the sandbox and then
# cannot write anything this update needs. Say so once, up front, instead of
# dying partway through with "Failed to download x-ui".
require_writable_update_paths() {
    local dir probe
    for dir in "$(dirname "${xui_folder}")" "/usr/bin"; do
        [[ -n "$dir" && -d "$dir" ]] || continue
        probe="${dir}/.x-ui-write-test.$$"
        # A real write test rather than [[ -w ]]: this runs as root, where a
        # permission bit means little and the test only reflects the file mode
        # and the mount flags, not an immutable attribute or a full filesystem.
        if ! : > "$probe" 2> /dev/null; then
            _fail "ERROR: ${dir} is not writable for this process (read-only mount, attribute or full filesystem). The panel's fallback updater cannot run inside the hardened systemd sandbox; update from the panel UI (which uses systemd-run) or run 'still-ui update' in a shell."
        fi
        rm -f "$probe"
    done
}

# Runs before any package or file changes, and again before stopping/replacing
# live files. Explicit Docker images are always refused even with a stale unit;
# init-bearing containers with a real unit remain supported unless XUI_IN_DOCKER=true.
require_service_unit() {
    if [[ "${XUI_IN_DOCKER:-}" == "true" ]]; then
        _fail "ERROR: This panel runs from a container image and cannot be updated in place. Update the image and recreate the container on the host with 'docker compose pull && docker compose up -d', or 'git pull && docker compose up -d --build' if you build it from the repository."
    fi
    local unit="${xui_service}/still-ui.service"
    [[ $release == "alpine" ]] && unit="/etc/init.d/still-ui"
    [[ -f "${unit}" ]] && return 0
    if [[ -f /.dockerenv || -f /run/.containerenv ]]; then
        _fail "ERROR: This panel runs from a container image and cannot be updated in place. Update the image and recreate the container on the host with 'docker compose pull && docker compose up -d', or 'git pull && docker compose up -d --build' if you build it from the repository."
    fi
    _fail "ERROR: still-ui service unit not installed."
}

# Major version of the local systemd, 0 when it cannot be determined. The
# SystemCallFilter=@system-service group only exists from systemd 239 on (other
# @-named groups exist since 231); on older versions an unknown group is not
# ignored safely, the filter stays in force and leaves a whitelist the panel
# cannot run under.
_xui_systemd_major_version() {
    local version=""
    if command -v systemctl > /dev/null 2>&1; then
        version="$(systemctl --version 2>/dev/null | awk 'NR == 1 {print $2}')"
    fi
    if [[ ! "$version" =~ ^[0-9]+$ ]]; then
        echo 0
        return 0
    fi
    echo "$version"
}

# The shipped units list hardening that older systemd does not know: the
# directive is logged and ignored at load time rather than rejected, so the
# panel still starts, only without that protection. Each entry is the systemd
# release that introduced the directive (systemd.exec(5)); everything else in
# the unit predates the oldest systemd install.sh supports (CentOS 7 has 219).
# SystemCallFilter= is listed because the drop-in only writes it from 239 on.
_xui_warn_unsupported_hardening() {
    local version entry missing=""
    version="$(_xui_systemd_major_version)"
    [[ "$version" -gt 0 ]] || return 0
    for entry in RestrictRealtime:231 ReadWritePaths:231 ProtectKernelTunables:232 \
        ProtectKernelModules:232 RestrictNamespaces:233 LockPersonality:235 \
        SystemCallFilter:239 ProtectHostname:242 RestrictSUIDSGID:242 \
        ProtectKernelLogs:244 ProtectClock:245; do
        if [[ "$version" -lt "${entry##*:}" ]]; then
            missing="${missing:+$missing, }${entry%%:*} (${entry##*:})"
        fi
    done
    [[ -n "$missing" ]] || return 0
    echo -e "${yellow}Note: systemd ${version} ignores part of the hardening in still-ui.service; the panel still starts.${plain}"
    echo "      Not applied, needs a newer systemd: ${missing}."
    if [[ "$version" -lt 231 ]]; then
        echo "      The panel's folders stay writable through ReadWriteDirectories=, the alias this script installs."
    fi
    echo "      The rest of the hardening is in force. Upgrade systemd to apply the above."
    return 0
}

# ProtectSystem=full makes /usr, /boot, /efi and /etc read-only. ProtectSystem=
# strict would make the whole hierarchy read-only (only the kernel API
# filesystems stay as they are), and that would break the panel's own use of
# /tmp. The panel's stores are configurable (XUI_DB_FOLDER, XUI_LOG_FOLDER,
# XUI_BIN_FOLDER), and XUI_MAIN_FOLDER is the folder install.sh/update.sh place
# the files in -- the unit's WorkingDirectory on a stock install, and what a
# relative XUI_BIN_FOLDER is resolved against. So a hard-coded list in the unit
# either misses a relocated store -- the panel then cannot write its own SQLite
# database and sits in a Restart=on-failure loop -- or forces the operator to
# edit a file that every install/update overwrites from the release tarball.
# install.sh and update.sh therefore regenerate the drop-in from the folders
# actually in use, and the unit's own ReadWritePaths only carry the
# plain-install defaults. A relocated store means re-running install or update:
# the drop-in is only written here.
_xui_service_write_paths_dropin() {
    # $1 is the env file to resolve the XUI_* folders from; callers pass nothing
    # and get the OS-specific path the unit itself uses.
    local env_file="${1:-}"
    local dropin_dir dropin temp_file
    local db_folder log_folder bin_folder main_folder
    local path line="" whitespace_paths="" seen_paths="" escaped_path

    if [[ -z "$env_file" ]]; then
        env_file="$(xui_env_file_path)"
    fi
    if [[ -r "$env_file" ]]; then
        set -a
        # shellcheck disable=SC1090
        source "$env_file"
        set +a
    fi

    # XUI_* wins over the script's own default: the unit hands that same env
    # file to the panel through EnvironmentFile=, so these are the folders it
    # will actually use.
    main_folder="${XUI_MAIN_FOLDER:-${xui_folder}}"
    db_folder="${XUI_DB_FOLDER:-/etc/still-ui}"
    log_folder="${XUI_LOG_FOLDER:-/var/log/still-ui}"
    # An empty XUI_BIN_FOLDER resolves to "bin" relative to the panel's working
    # directory, which the unit sets to the main folder.
    bin_folder="${XUI_BIN_FOLDER:-bin}"
    if [[ "$bin_folder" != /* ]]; then
        bin_folder="${main_folder%/}/${bin_folder#./}"
    fi

    for path in "$db_folder" "$log_folder" "$bin_folder" "$main_folder" /etc/still-xray; do
        [[ "$path" == /* ]] || continue
        # ReadWritePaths= is a whitespace-separated list, and a folder whose
        # name contains whitespace cannot be written into it without relying on
        # quoting. A wrong entry makes systemd reject the whole drop-in and the
        # panel would not start, so leave such a folder out and say so instead.
        if [[ "$path" != "${path//[[:space:]]/}" ]]; then
            whitespace_paths="${whitespace_paths:+$whitespace_paths }$path"
            continue
        fi
        case " $seen_paths " in
            *" $path "*) continue ;;
        esac
        seen_paths="${seen_paths}${seen_paths:+ }$path"
        # systemd expands %-specifiers in unit files, so a folder name carrying
        # a literal % has to be written as %%, or the entry stops naming the
        # folder systemd is meant to keep writable.
        escaped_path="${path//%/%%}"
        line="${line} -${escaped_path}"
    done
    if [[ -n "$whitespace_paths" ]]; then
        echo "Warning: these folders contain whitespace and were left out of" >&2
        echo "         10-xui-sandbox.conf: $whitespace_paths" >&2
        echo "         The panel cannot write to them under the unit's sandbox." >&2
    fi
    line="${line# }"
    [[ -n "$line" ]] || return 1

    dropin_dir="${xui_service}/still-ui.service.d"
    dropin="${dropin_dir}/10-xui-sandbox.conf"
    temp_file="${dropin}.tmp.$$"

    mkdir -p "$dropin_dir" || return 1
    cat > "$temp_file" << EOF
# Regenerated by install.sh/update.sh on every install and update: edits here
# are lost, and the list only reflects the XUI_* variables read from
# ${env_file} at that moment. Re-run install/update after moving a store.
# It lists the folders the panel writes to. Put local additions in their own
# drop-in, for example 20-x-ui-local.conf, which nothing here touches.
[Service]
ReadWritePaths=${line}
ReadWriteDirectories=${line}
EOF
    if [[ "$(_xui_systemd_major_version)" -ge 239 ]]; then
        cat >> "$temp_file" << 'EOF'
# @system-service needs systemd >= 239; on older versions the unknown group
# would leave the panel with a filter it cannot start under (x-ui.service.*).
SystemCallFilter=@system-service
SystemCallErrorNumber=EPERM
EOF
    fi
    if [[ ! -s "$temp_file" ]]; then
        rm -f "$temp_file"
        return 1
    fi
    chmod 644 "$temp_file"
    mv -f "$temp_file" "$dropin" || { rm -f "$temp_file"; return 1; }
    if command -v systemctl > /dev/null 2>&1; then
        systemctl daemon-reload > /dev/null 2>&1 || true
    fi
    return 0
}

# Lands a systemd unit file at ${xui_service}/still-ui.service via a temp file +
# atomic mv, so a failed cp or an interrupted mv never leaves a
# truncated unit file at the live path -- systemd would then fail to parse
# it on the next daemon-reload/start. Same pattern already used for
# /usr/bin/still-ui elsewhere in this script. source is a unit file already
# extracted from the release tarball.
_install_xui_service_unit() {
    local source="$1"
    local dest="${xui_service}/still-ui.service"
    local temp_file="${dest}.tmp.$$"

    rm -f "$temp_file"
    if ! cp -f "$source" "$temp_file" > /dev/null 2>&1; then
        rm -f "$temp_file"
        return 1
    fi
    if [[ ! -s "$temp_file" ]]; then
        rm -f "$temp_file"
        return 1
    fi
    mv -f "$temp_file" "$dest"
    if [[ $? -ne 0 ]]; then
        rm -f "$temp_file"
        return 1
    fi
    if ! _xui_service_write_paths_dropin; then
        echo -e "${yellow}Warning: could not refresh ${xui_service}/still-ui.service.d/10-xui-sandbox.conf.${plain}"
        echo -e "${yellow}If XUI_DB_FOLDER or XUI_LOG_FOLDER points outside /etc/still-ui and /var/log/still-ui, the panel may not be able to write to it under ProtectSystem=full.${plain}"
    fi
    if ! _still_memory_dropin; then
        echo -e "${yellow}Warning: could not write the panel memory ceiling drop-in.${plain}"
    fi
    _xui_warn_unsupported_hardening
    return 0
}

update_x-ui() {
    local parent_dir archive
    parent_dir="$(dirname "${xui_folder}")"
    cd "${parent_dir}" || _fail "ERROR: Cannot enter parent directory ${parent_dir}"

    if [ -f "${xui_folder}/x-ui" ]; then
        current_xui_version=$("${xui_folder}/x-ui" -v)
        echo -e "${green}Current still-ui version: ${current_xui_version}${plain}"
    else
        _fail "ERROR: Current still-ui version: unknown"
    fi

    update_stage_dir="$(mktemp -d "${parent_dir}/.still-ui-update.XXXXXX")" ||
        _fail "ERROR: Cannot create a scratch folder next to ${xui_folder}; the running panel was not touched"
    archive="${update_stage_dir}/still-ui-linux-$(arch).tar.gz"

    # STILL_UI_ARCHIVE=<path to still-ui-linux-<arch>.tar.gz> updates from a local archive
    # (an offline server or a test build).
    local local_archive="${STILL_UI_ARCHIVE:-}"
    if [[ -n "${local_archive}" ]]; then
        [[ -s "${local_archive}" ]] || _fail "ERROR: STILL_UI_ARCHIVE=${local_archive} does not exist or is empty"
        cp -f "${local_archive}" "${archive}" || _fail "ERROR: cannot copy ${local_archive}"
        tag_version="local archive"
        echo -e "${green}Updating from ${local_archive}${plain}"
    else
        echo -e "${green}Downloading new still-ui version...${plain}"

        # XUI_UPDATE_TAG names the release to install: the panel updater and the
        # still-ui menu set it to the release whose update.sh they checked
        # against its SHA256SUMS. Empty keeps the default latest-stable flow.
        # still-ui publishes no rolling dev build.
        _check_update_tag "${XUI_UPDATE_TAG}"
        if [[ -n "${XUI_UPDATE_TAG}" ]]; then
            tag_version="${XUI_UPDATE_TAG}"
            echo -e "${green}Using update tag: ${tag_version}${plain}"
        else
            tag_version=$("${curl_cmd[@]}" -Ls "https://api.github.com/repos/Dv2Corn/still-ui/releases/latest" 2> /dev/null | sed -nE 's/.*"tag_name"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/p')
            if [[ -z "$tag_version" ]]; then
                _fail "ERROR: Failed to fetch still-ui version, it may be due to GitHub API restrictions, please try it later"
            fi
        fi
        _check_update_tag "$tag_version"
        echo -e "Got still-ui latest version: ${tag_version}, beginning the installation..."
        # x-ui.sh, x-ui.rc and the unit files ship in every still-ui release archive, built
        # from the same commit as the binary, so nothing is fetched from the repository.
        "${curl_cmd[@]}" -fLRo "${archive}" "https://github.com/Dv2Corn/still-ui/releases/download/${tag_version}/still-ui-linux-$(arch).tar.gz" 2> /dev/null
        if [[ $? -ne 0 ]]; then
            _fail "ERROR: Failed to download still-ui, please be sure that your server can access GitHub"
        fi
        if [[ ! -s "${archive}" ]]; then
            _fail "ERROR: Downloaded still-ui release archive is empty, please be sure that your server can access GitHub"
        fi
        _verify_update_checksum "${archive}" \
            "https://github.com/Dv2Corn/still-ui/releases/download/${tag_version}/still-ui-linux-$(arch).tar.gz.sha256"
    fi

    if [[ -e "${xui_folder}/" ]]; then
        require_service_unit
        # Everything that can fail without a network is checked and backed up
        # while the panel still runs. The unit file / init script stays in place
        # (it is overwritten below), so a failed update can always be retried.
        _stage_update_archive "${archive}"
        _backup_current_install
        echo -e "${green}Stopping still-ui...${plain}"
        update_stopped=1
        if [[ $release == "alpine" ]]; then
            rc-service still-ui stop > /dev/null 2>&1
        else
            systemctl stop still-ui > /dev/null 2>&1
        fi
        # Kill any leftover mtg (MTProto) sidecars. x-ui runs them outside its own
        # lifecycle, so on Linux a stale one can survive the stop and keep holding
        # an inbound port with an outdated secret, silently breaking new clients.
        # The new panel respawns a clean mtg per inbound on next start.
        pkill -f 'mtg-linux-[^ ]* run ' > /dev/null 2>&1 || true
        pkill -f 'tuic-server.*-c .*bin/tuic/tuic_[0-9]+\.json' > /dev/null 2>&1 || true
        echo -e "${green}Removing old still-ui version...${plain}"
        update_rollback_files=1
        # A template the installed unit links to stays (upstream #7321).
        local template
        for template in still-ui.service x-ui.service.debian x-ui.service.arch x-ui.service.rhel; do
            if [[ ! "${xui_folder}/${template}" -ef "${xui_service}/still-ui.service" ]]; then
                rm -f "${xui_folder}/${template}" > /dev/null 2>&1
            fi
        done
        rm -f "${xui_folder}/x-ui" > /dev/null 2>&1
        rm -f "${xui_folder}/x-ui.sh" > /dev/null 2>&1
        echo -e "${green}Removing old mtg version...${plain}"
        rm -f "${xui_folder}/bin/mtg-linux-$(arch)" > /dev/null 2>&1
        echo -e "${green}Removing old xray version...${plain}"
        rm -f "${xui_folder}/bin/xray-linux-$(arch)" > /dev/null 2>&1
        echo -e "${green}Removing old README and LICENSE file...${plain}"
        rm -f "${xui_folder}/bin/README.md" > /dev/null 2>&1
        rm -f "${xui_folder}/bin/LICENSE" > /dev/null 2>&1
        rm -f "${xui_folder}/bin/tuic-server" > /dev/null 2>&1
        rm -rf "${xui_folder}/bin/tuic" > /dev/null 2>&1
    else
        _fail "ERROR: still-ui not installed."
    fi

    echo -e "${green}Installing new still-ui version...${plain}"
    # Apply precisely the tree we validated, keeping files that are not in
    # the archive. Failure on either side of the pipe triggers rollback.
    if ! (set -o pipefail; tar -cf - -C "${update_stage_dir}/still-ui" . | tar -xf - -C "${xui_folder}"); then
        _fail "ERROR: Failed to apply staged still-ui files into ${xui_folder}"
    fi
    cd "${xui_folder}" || _fail "ERROR: Failed to enter ${xui_folder}"
    if ! is_nonempty_regular_file x-ui || ! is_nonempty_regular_file x-ui.sh; then
        _fail "ERROR: Installed x-ui binary or x-ui.sh is invalid in ${xui_folder}"
    fi
    chmod +x x-ui > /dev/null 2>&1

    # The setup helpers ship in the archive. An archive older than still-setup.sh
    # has none: the memory drop-in and the Xray mode in use are kept, except that
    # a release without still-xray.service gets Xray back inside the panel.
    if [[ -s "${xui_folder}/still-setup.sh" ]]; then
        # shellcheck source=still-setup.sh
        source "${xui_folder}/still-setup.sh"
    else
        _still_memory_dropin() { return 1; }
        _still_xray_unit() {
            local f
            [[ -s "${xui_folder}/still-xray.service" ]] && return 0
            for f in /etc/default/still-ui /etc/conf.d/still-ui /etc/sysconfig/still-ui; do
                [[ -f "$f" ]] && sed -i '/^[[:space:]]*\(export[[:space:]]\+\)\?XUI_XRAY_UNIT=/d' "$f"
            done
            systemctl disable --now still-xray > /dev/null 2>&1
            return 1
        }
    fi

    # Check the system's architecture and rename the file accordingly.
    # The panel binary maps GOARCH=arm to "arm32" (internal/xray/process.go),
    # so the Xray binary must be named xray-linux-arm32; mtg keeps plain "arm".
    if [[ $(arch) == "armv5" || $(arch) == "armv6" || $(arch) == "armv7" ]]; then
        mv bin/xray-linux-$(arch) bin/xray-linux-arm32 > /dev/null 2>&1
        chmod +x bin/xray-linux-arm32 > /dev/null 2>&1
        if [[ -f bin/mtg-linux-$(arch) ]]; then
            mv bin/mtg-linux-$(arch) bin/mtg-linux-arm > /dev/null 2>&1
            chmod +x bin/mtg-linux-arm > /dev/null 2>&1
        fi
    fi

    chmod +x x-ui bin/xray-linux-$(arch) > /dev/null 2>&1
    if [[ -f bin/mtg-linux-arm ]]; then
        chmod +x bin/mtg-linux-arm > /dev/null 2>&1
    elif [[ -f bin/mtg-linux-$(arch) ]]; then
        chmod +x bin/mtg-linux-$(arch) > /dev/null 2>&1
    fi

    # Nothing downloads after the stop: the panel's Xray, and with it any Panel Traffic
    # Outbound bridge that XUI_UPDATE_PROXY points at, is down from here on.
    echo -e "${green}Installing x-ui.sh script...${plain}"
    xui_script_temp="/usr/bin/still-ui-temp.$$"
    rm -f "${xui_script_temp}"
    if ! cp -f "${xui_folder}/x-ui.sh" "${xui_script_temp}" > /dev/null 2>&1 || [[ ! -s "${xui_script_temp}" ]]; then
        rm -f "${xui_script_temp}"
        _fail "ERROR: The still-ui release archive has no x-ui.sh; try running the update again"
    fi
    mv -f "${xui_script_temp}" /usr/bin/still-ui
    if [[ $? -ne 0 ]]; then
        rm -f "${xui_script_temp}"
        _fail "ERROR: Failed to install x-ui.sh script"
    fi

    xui_script_temp=""
    chmod +x "${xui_folder}/x-ui.sh" > /dev/null 2>&1
    chmod +x /usr/bin/still-ui > /dev/null 2>&1
    mkdir -p /var/log/still-ui > /dev/null 2>&1

    echo -e "${green}Changing owner...${plain}"
    chown -R root:root "${xui_folder}" > /dev/null 2>&1

    if [[ -f /usr/local/libexec/3x-ui-pg-maintenance ]]; then
        echo -e "${green}Refreshing PostgreSQL maintenance runner...${plain}"
        if install -m 0755 -o root -g root "${xui_folder}/x-ui" /usr/local/libexec/3x-ui-pg-maintenance.new; then
            mv -f /usr/local/libexec/3x-ui-pg-maintenance.new /usr/local/libexec/3x-ui-pg-maintenance
        else
            rm -f /usr/local/libexec/3x-ui-pg-maintenance.new
            _fail "ERROR: Failed to refresh PostgreSQL maintenance runner"
        fi
    fi

    if [ -f "${xui_folder}/bin/config.json" ]; then
        echo -e "${green}Changing on config file permissions...${plain}"
        chmod 640 "${xui_folder}/bin/config.json" > /dev/null 2>&1
    fi

    # Finish the schema/data migrations before the service starts.
    echo -e "${green}Migrating database...${plain}"
    # The old binary may not read a migrated database: from here on a failure
    # only restarts the panel (with the new files) instead of rolling back.
    update_rollback_files=0
    if ! "${xui_folder}/x-ui" migrate; then
        # Neither version is safe on a half-migrated database: the panel stays stopped
        # (upstream #7321); the old unit is still installed, so the update can be rerun.
        update_stopped=0
        _fail "ERROR: Database migration failed; still-ui was not started. Fix the migration error and rerun the update."
    fi
    setup_fail2ban
    refresh_ip_ssl_job

    if [[ $release == "alpine" ]]; then
        echo -e "${green}Installing startup unit x-ui.rc...${plain}"
        xui_rc_temp="/etc/init.d/still-ui.tmp.$$"
        rm -f "${xui_rc_temp}"
        if ! cp -f "${xui_folder}/x-ui.rc" "${xui_rc_temp}" > /dev/null 2>&1 || [[ ! -s "${xui_rc_temp}" ]]; then
            rm -f "${xui_rc_temp}"
            _fail "ERROR: The still-ui release archive has no x-ui.rc; try running the update again"
        fi
        mv -f "${xui_rc_temp}" /etc/init.d/still-ui
        if [[ $? -ne 0 ]]; then
            rm -f "${xui_rc_temp}"
            _fail "ERROR: Failed to install startup unit x-ui.rc"
        fi
        xui_rc_temp=""
        chmod +x /etc/init.d/still-ui > /dev/null 2>&1
        chown root:root /etc/init.d/still-ui > /dev/null 2>&1
        rc-update add still-ui > /dev/null 2>&1
        rc-service still-ui start > /dev/null 2>&1
    else
        if [ -f "still-ui.service" ]; then
            echo -e "${green}Installing systemd unit...${plain}"
            if ! _install_xui_service_unit "still-ui.service"; then
                echo -e "${red}Failed to copy still-ui.service${plain}"
                exit 1
            fi
        else
            service_installed=false
            case "${release}" in
                ubuntu | debian | armbian)
                    if [ -f "x-ui.service.debian" ]; then
                        echo -e "${green}Installing debian-like systemd unit...${plain}"
                        if _install_xui_service_unit "x-ui.service.debian"; then
                            service_installed=true
                        fi
                    fi
                    ;;
                arch | manjaro | parch)
                    if [ -f "x-ui.service.arch" ]; then
                        echo -e "${green}Installing arch-like systemd unit...${plain}"
                        if _install_xui_service_unit "x-ui.service.arch"; then
                            service_installed=true
                        fi
                    fi
                    ;;
                *)
                    if [ -f "x-ui.service.rhel" ]; then
                        echo -e "${green}Installing rhel-like systemd unit...${plain}"
                        if _install_xui_service_unit "x-ui.service.rhel"; then
                            service_installed=true
                        fi
                    fi
                    ;;
            esac

            # The archive was checked for the unit before the stop
            # (_stage_update_archive); the units are never fetched from GitHub.
            if [ "$service_installed" = false ]; then
                _fail "ERROR: Failed to install the systemd unit from the release archive"
            fi
        fi
        chown root:root ${xui_service}/still-ui.service > /dev/null 2>&1
        chmod 644 ${xui_service}/still-ui.service > /dev/null 2>&1
        _still_xray_unit || echo -e "${yellow}Xray stays inside the panel process.${plain}"
        systemctl daemon-reload > /dev/null 2>&1
        systemctl enable still-ui > /dev/null 2>&1
        systemctl start still-ui > /dev/null 2>&1
    fi

    config_after_update

    echo -e "${green}still-ui ${tag_version}${plain} updating finished, it is running now..."
    echo -e ""
    echo -e "┌───────────────────────────────────────────────────────┐
│  ${blue}still-ui control menu usages (subcommands):${plain}              │
│                                                       │
│  ${blue}still-ui${plain}              - Admin Management Script          │
│  ${blue}still-ui start${plain}        - Start                            │
│  ${blue}still-ui stop${plain}         - Stop                             │
│  ${blue}still-ui restart${plain}      - Restart                          │
│  ${blue}still-ui status${plain}       - Current Status                   │
│  ${blue}still-ui settings${plain}     - Current Settings                 │
│  ${blue}still-ui enable${plain}       - Enable Autostart on OS Startup   │
│  ${blue}still-ui disable${plain}      - Disable Autostart on OS Startup  │
│  ${blue}still-ui log${plain}          - Check logs                       │
│  ${blue}still-ui banlog${plain}       - Check Fail2ban ban logs          │
│  ${blue}still-ui update${plain}       - Update                           │
│  ${blue}still-ui legacy${plain}       - Legacy version                   │
│  ${blue}still-ui install${plain}      - Install                          │
│  ${blue}still-ui uninstall${plain}    - Uninstall                        │
└───────────────────────────────────────────────────────┘"
}

echo -e "${green}Running...${plain}"
prepare_update_environment
require_service_unit
require_writable_update_paths
install_base
update_x-ui
