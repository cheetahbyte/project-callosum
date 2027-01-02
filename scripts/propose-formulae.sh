#!/bin/bash
set -euo pipefail
version=$1 formulae=$2
branch=formula-$version
main=$(gh api "repos/$GITHUB_REPOSITORY/git/ref/heads/main" -q .object.sha)
gh api "repos/$GITHUB_REPOSITORY/git/refs" -f ref="refs/heads/$branch" -f sha="$main" > /dev/null
jq -n --arg repo "$GITHUB_REPOSITORY" --arg branch "$branch" --arg main "$main" \
    --arg title "release(brew): Callosum $version" \
    --arg callosum "$(base64 -w0 "$formulae/callosum.rb")" --arg axon "$(base64 -w0 "$formulae/axon.rb")" '{
    query: "mutation($input: CreateCommitOnBranchInput!) { createCommitOnBranch(input: $input) { commit { url } } }",
    variables: {input: {
        branch: {repositoryNameWithOwner: $repo, branchName: $branch},
        message: {headline: $title}, expectedHeadOid: $main,
        fileChanges: {additions: [{path: "Formula/callosum.rb", contents: $callosum}, {path: "Formula/axon.rb", contents: $axon}]}
    }}}' | gh api graphql --input -
if ! gh pr create --base main --head "$branch" --title "release(brew): Callosum $version" --body "Homebrew installs Callosum $version once this is merged."; then
    echo "Open and merge the formula update: $GITHUB_SERVER_URL/$GITHUB_REPOSITORY/compare/main...$branch?expand=1" >> "$GITHUB_STEP_SUMMARY"
fi
