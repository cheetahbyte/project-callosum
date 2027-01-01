class Axon < Formula
  desc "TUI for the Callosum coding agent runtime"
  homepage "https://github.com/cheetahbyte/project-callosum"
  license "AGPL-3.0-only"
  head "https://github.com/cheetahbyte/project-callosum.git", branch: "main"

  depends_on "go" => :build
  depends_on "cheetahbyte/callosum/callosum"

  def install
    cd "apps/axon" do
      system "go", "build", *std_go_args, "./cmd/axon"
    end
  end

  test do
    assert_match(/^axon @ /, shell_output("#{bin}/axon version"))
    assert_match "Usage: callosum", shell_output("#{formula_opt_bin("callosum")}/callosum --help")
  end
end
