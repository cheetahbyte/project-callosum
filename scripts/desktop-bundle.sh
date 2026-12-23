# Shared by the release packager and installer.
shopt -s dotglob nullglob
marker=Contents/Resources/callosum-local-package
marker_text="project-callosum local desktop package v4"
standalone_marker_text="project-callosum local desktop package v3"
protected_marker_text="project-callosum protected desktop package v2"
standalone_protected_marker_text="project-callosum protected desktop package v1"
embedded_profile=Contents/embedded.provisionprofile
previous_marker_text="project-callosum local desktop package v2"
legacy_marker_text="project-callosum local desktop package v1"
icon=Cortex-Lagoon
legacy_executables=(Contents/MacOS/CallosumDesktop Contents/MacOS/callosum Contents/MacOS/callosum-review)
computer_alias=Contents/MacOS/callosum-computer
legacy_files=(Contents/Info.plist "$marker" Contents/_CodeSignature/CodeResources "${legacy_executables[@]}")
previous_files=("${legacy_files[@]}" Contents/Resources/Assets.car "Contents/Resources/$icon.icns")
files=("${previous_files[@]}" "$computer_alias")
dirs=(Contents Contents/MacOS Contents/Resources Contents/_CodeSignature)

child_count_is() {
    local entries=("$1"/*)
    [[ ${#entries[@]} -eq $2 ]]
}

verified_bundle() {
    local bundle=$1 expected_marker=$2 path resource_count=3 contents_count=4
    local expected_files=("${previous_files[@]}") expected_execs=("${legacy_executables[@]}")
    local alias=false alias_count=0
    case $expected_marker in
        "$protected_marker_text") expected_files+=("$embedded_profile"); contents_count=5; alias=true ;;
        "$marker_text") alias=true ;;
        "$standalone_protected_marker_text")
            expected_files+=("$embedded_profile" "$computer_alias"); expected_execs+=("$computer_alias"); contents_count=5 ;;
        "$standalone_marker_text") expected_files+=("$computer_alias"); expected_execs+=("$computer_alias") ;;
        "$previous_marker_text") expected_files=("${previous_files[@]}") ;;
        "$legacy_marker_text") expected_files=("${legacy_files[@]}"); resource_count=1 ;;
        *) return 1 ;;
    esac
    [[ ! -L "$bundle" && -d "$bundle" ]] || return 1
    for path in "${dirs[@]}"; do
        [[ ! -L "$bundle/$path" && -d "$bundle/$path" ]] || return 1
    done
    if $alias; then
        [[ -L "$bundle/$computer_alias" && $(readlink "$bundle/$computer_alias") == callosum ]] || return 1
        alias_count=1
    fi
    child_count_is "$bundle" 1 && child_count_is "$bundle/Contents" "$contents_count" &&
        child_count_is "$bundle/Contents/MacOS" "$((${#expected_execs[@]} + alias_count))" && child_count_is "$bundle/Contents/Resources" "$resource_count" &&
        child_count_is "$bundle/Contents/_CodeSignature" 1 || return 1
    for path in "${expected_files[@]}"; do
        [[ ! -L "$bundle/$path" && -f "$bundle/$path" ]] || return 1
    done
    for path in "${expected_execs[@]}"; do
        [[ -x "$bundle/$path" ]] || return 1
    done
    printf '%s\n' "$expected_marker" | cmp -s - "$bundle/$marker" || return 1
    # Recursively verify the bundle seal; signing is always inside-out.
    /usr/bin/codesign --verify --deep --strict "$bundle"
}

replaceable_bundle() {
    verified_bundle "$1" "$marker_text" || verified_bundle "$1" "$protected_marker_text" ||
        verified_bundle "$1" "$standalone_marker_text" || verified_bundle "$1" "$standalone_protected_marker_text" ||
        verified_bundle "$1" "$previous_marker_text" ||
        verified_bundle "$1" "$legacy_marker_text"
}
