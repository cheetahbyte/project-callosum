class Axon < Formula
  desc "TUI for the Callosum coding agent runtime"
  homepage "https://github.com/cheetahbyte/project-callosum"
  version "0.3.1"
  license "AGPL-3.0-only"

  head do
    url "https://github.com/cheetahbyte/project-callosum.git", branch: "main"

    depends_on "go" => :build
  end

  depends_on "cheetahbyte/callosum/callosum"

  on_macos do
    on_arm do
      url "https://github.com/cheetahbyte/project-callosum/releases/download/v0.3.1/axon-0.3.1-darwin-arm64.tar.gz"
      sha256 "3d72af7ec67236bfa92c065986caf17f853c20b8550f1568b99a93ffa833ae4c"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/cheetahbyte/project-callosum/releases/download/v0.3.1/axon-0.3.1-linux-arm64.tar.gz"
      sha256 "ad4a0b5e36bac386bd59641507ed0f847171a3931cc1943f39221736a787d9f8"
    end
    on_intel do
      url "https://github.com/cheetahbyte/project-callosum/releases/download/v0.3.1/axon-0.3.1-linux-amd64.tar.gz"
      sha256 "45b9b845b091bb343627209d6312e7cf08e78ccba555bdf6364224efc86479d2"
    end
  end

  def install
    if build.head?
      cd "apps/axon" do
        system "go", "build", *std_go_args, "./cmd/axon"
      end
    else
      bin.install "axon"
    end
  end

  test do
    assert_match(/^axon @ /, shell_output("#{bin}/axon version"))
    assert_match "Usage: callosum", shell_output("#{formula_opt_bin("callosum")}/callosum --help")
  end
end
