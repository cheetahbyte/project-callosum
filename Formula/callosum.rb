class Callosum < Formula
  desc "Local-first runtime for coding agents and persistent assistants"
  homepage "https://github.com/cheetahbyte/project-callosum"
  license all_of: ["AGPL-3.0-only", "Apache-2.0"]
  head "https://github.com/cheetahbyte/project-callosum.git", branch: "main"

  depends_on "bun" => :build
  depends_on "go" => :build

  def install
    system "go", "build", *std_go_args, "./cmd/callosum"
    cd "apps/web" do
      system "bun", "install", "--frozen-lockfile"
      system "bun", "--bun", "vite", "build", "--mode", "live", "--outDir", pkgshare/"web", "--emptyOutDir"
    end
  end

  test do
    assert_match "Usage: callosum", shell_output("#{bin}/callosum --help")
    assert_path_exists pkgshare/"web/index.html"
  end
end
