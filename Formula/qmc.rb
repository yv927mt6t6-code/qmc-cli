class Qmc < Formula
  desc "量子密信命令行工具：定时签到 + Telegram 通知"
  homepage "https://github.com/yv927mt6t6-code/qmc-cli"
  version "1.0.1-test"
  license "MIT"

  # 按平台和架构选产物：六个平台的二进制在 Release 里各有一个 tar.gz。
  # Homebrew 的 OS 模块只有 mac?/linux?，Windows 用 RUBY_PLATFORM 判断。
  windows = RUBY_PLATFORM.include?("mswin") || RUBY_PLATFORM.include?("mingw")

  if OS.mac?
    if Hardware::CPU.arm?
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-darwin-arm64.tar.gz"
      sha256 "1cf9b2dea1d5aa2e491d99e613069b51e0a0e73acb51d68fcd5f6348539d2950"
    else
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-darwin-amd64.tar.gz"
      sha256 "9fad989c3a17ed7a77521909f3ea7f9a761451f5db7c3a1464a30bc20e6d9be2"
    end
  elsif OS.linux?
    if Hardware::CPU.arm?
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-linux-arm64.tar.gz"
      sha256 "d26a72cf1148c772f0c00d43cfbe436c101dffa462c4f98038138807a07fb7f8"
    else
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-linux-amd64.tar.gz"
      sha256 "992f6c50ba00b2fe769af8d8cbcaf331277764959a6d126d5840c8f4a62143d8"
    end
  elsif windows
    if Hardware::CPU.arm?
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-windows-arm64.exe.tar.gz"
      sha256 "74ec293c67ab00760f51670e4f5ceefd5a3ba938783d11fbfc96cd4f3f911bec"
    else
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-windows-amd64.exe.tar.gz"
      sha256 "7e3f203512ad1782a99e32e7bc097e4bcac9397d711fbd8d860bc2551edc7cd6"
    end
  end

  def install
    if RUBY_PLATFORM.include?("mswin") || RUBY_PLATFORM.include?("mingw")
      bin.install "qmc.exe"
    else
      bin.install "qmc"
    end
  end

  def caveats
    <<~EOS
      Homebrew 7 起，第三方 tap 要先信任才能安装。如果上面报
      「untrusted tap」，先跑一次：

        brew trust yv927mt6t6-code/qmc

      qmc 需要一个 .env 配置文件（手机号、密码、考勤点名称）。
      它不在 Homebrew 的安装目录里 —— 请自己建一个运行目录，
      把 .env 和 qmc 放在同一个目录，程序的定时任务会指向那里：

        mkdir -p ~/.config/qmc
        curl -sLO https://raw.githubusercontent.com/yv927mt6t6-code/qmc-cli/main/.env.example
        mv .env.example ~/.config/qmc/.env
        chmod 600 ~/.config/qmc/.env
        $EDITOR ~/.config/qmc/.env

      然后把二进制也放进那个目录，再装定时任务：

        ln -sf $(which qmc) ~/.config/qmc/qmc
        cd ~/.config/qmc && qmc schedule install

      详细说明见 https://github.com/yv927mt6t6-code/qmc-cli#下载与安装
    EOS
  end
end
