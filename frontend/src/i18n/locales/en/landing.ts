export default {
  batchImageGuide: {
    title: 'Batch Image Generation',
    description: 'Submit multiple prompts in one job and download the generated images when complete'
  },
  // Home Page
  home: {
    viewOnGithub: 'View on GitHub',
    viewDocs: 'View Documentation',
    docs: 'Docs',
    switchToLight: 'Switch to Light Mode',
    switchToDark: 'Switch to Dark Mode',
    dashboard: 'Dashboard',
    login: 'Login',
    getStarted: 'Get Started',
    goToDashboard: 'Go to Dashboard',
    // User-focused value proposition
    heroSubtitle: 'One Key, All AI Models',
    heroDescription: 'No need to manage multiple subscriptions. Access Claude, GPT, Gemini and more with a single API key',
    tags: {
      subscriptionToApi: 'Subscription to API',
      stickySession: 'Session Persistence',
      realtimeBilling: 'Pay As You Go'
    },
    // Pain points section
    painPoints: {
      title: 'Sound Familiar?',
      items: {
        expensive: {
          title: 'High Subscription Costs',
          desc: 'Paying for multiple AI subscriptions that add up every month'
        },
        complex: {
          title: 'Account Chaos',
          desc: 'Managing scattered accounts and API keys across different platforms'
        },
        unstable: {
          title: 'Service Interruptions',
          desc: 'Single accounts hitting rate limits and disrupting your workflow'
        },
        noControl: {
          title: 'No Usage Control',
          desc: "Can't track where your money goes or limit team member usage"
        }
      }
    },
    // Solutions section
    solutions: {
      title: 'We Solve These Problems',
      subtitle: 'Three simple steps to stress-free AI access'
    },
    features: {
      unifiedGateway: 'One-Click Access',
      unifiedGatewayDesc: 'Get a single API key to call all connected AI models. No separate applications needed.',
      multiAccount: 'Always Reliable',
      multiAccountDesc: 'Smart routing across multiple upstream accounts with automatic failover. Say goodbye to errors.',
      balanceQuota: 'Pay What You Use',
      balanceQuotaDesc: 'Usage-based billing with quota limits. Full visibility into team consumption.'
    },
    // Comparison section
    comparison: {
      title: 'Why Choose Us?',
      headers: {
        feature: 'Comparison',
        official: 'Official Subscriptions',
        us: 'Our Platform'
      },
      items: {
        pricing: {
          feature: 'Pricing',
          official: 'Fixed monthly fee, pay even if unused',
          us: 'Pay only for what you use'
        },
        models: {
          feature: 'Model Selection',
          official: 'Single provider only',
          us: 'Switch between models freely'
        },
        management: {
          feature: 'Account Management',
          official: 'Manage each service separately',
          us: 'Unified key, one dashboard'
        },
        stability: {
          feature: 'Stability',
          official: 'Single account rate limits',
          us: 'Multi-account pool, auto-failover'
        },
        control: {
          feature: 'Usage Control',
          official: 'Not available',
          us: 'Quotas & detailed analytics'
        }
      }
    },
    providers: {
      title: 'Supported AI Models',
      description: 'One API, Multiple Choices',
      supported: 'Supported',
      soon: 'Soon',
      claude: 'Claude',
      gemini: 'Gemini',
      antigravity: 'Antigravity',
      more: 'More'
    },
    // CTA section
    cta: {
      title: 'Ready to Get Started?',
      description: 'Sign up now and get free trial credits to experience seamless AI access',
      button: 'Sign Up Free'
    },
    footer: {
      allRightsReserved: 'All rights reserved.'
    },
    clarity: {
      statusPill: 'Unified AI API Gateway · Operational',
      stageHeader: 'Live Gateway Routing Hub · Switch protocol or target model',
      stageLatency: 'Avg Latency',
      stageDiscount: 'Pay As You Go',
      stepProtocol: '1. Select Protocol',
      stepModels: '2. Routed Target Model',
      simulateBtn: 'Send Test Request',
      simulateSuccess: '200 OK · Routed',
      hubTitle: 'Router Hub',
      hubSubtitle: 'Sticky · Failover',
      copied: 'Copied',
      copy: 'Copy',
      snippetNote: 'Drop-in SDK compatible, swap Base URL to connect',
      modelsHeading: 'Supported Model Families',
      authReceiptBadge: 'Live Billing Ledger',
      authModel: 'Model',
      authProtocol: 'Protocols',
      authProtocolVal: 'OpenAI / Anthropic',
      authBilling: 'Billing',
      authBillingVal: 'Transparent Token Metering',
      authSla: 'High Availability',
      authBalance: 'No Expiration',
      authPay: 'Instant Top-up'
    },
    editorial: {
      navAgentConfig: 'Agent Setup',
      heroCompatibilityNote: 'Native Anthropic, OpenAI Responses / Chat, and Gemini endpoints with unified model routing.',
      oneClickImportLabel: 'One-click import',
      overviewTitle: 'Gateway Overview',
      overviewLiveSubtitle: 'Live catalog coverage across connected upstream platforms.',
      overviewFallbackSubtitle: 'Unified routing across major model families and standard protocols.',
      kpiModelsLabel: 'Available Models',
      kpiPlatformsLabel: 'Platforms',
      pricingTitle: 'Transparent Pay-As-You-Go Pricing',
      pricingLiveSubtitle: 'Synced from the public model directory. Rates shown in USD per 1M tokens.',
      pricingFallbackSubtitle: 'Standard reference rates per 1M tokens. Sign in to view live group multipliers.',
      viewAllModels: 'View all {count} models',
      exploreModelPlaza: 'Open Model Plaza',
      colModel: 'Model',
      colInput: 'Input / 1M',
      colCacheInput: 'Cached Input / 1M',
      colOutput: 'Output / 1M',
      quickstartTitle: 'Connect in Three Steps',
      quickstartSubtitle: 'Create an API key, swap your Base URL, and send your first request.',
      step1Title: 'Create an API Key',
      step1Desc: 'Sign in to the console and generate a key from the API Keys page.',
      step1ActionAuth: 'Manage API Keys',
      step2Title: 'Set the Base URL',
      step2Desc: 'Point your SDK or coding agent endpoint to our compatible gateway.',
      step3Title: 'Send Your First Request',
      step3Desc: 'Keep your existing OpenAI, Anthropic, or Gemini SDK code unchanged.',
      fullApiDocs: 'View full API reference',
      agentsTitle: 'Choose Your AI Agent',
      agentsSubtitle: 'Import in one click with CC Switch or magpie, or follow the step-by-step setup guide.',
      fullGuideLink: 'Full Setup Guide',
      viewConfig: 'View Setup',
      agentBannerText: 'Native one-click setup for CC Switch and magpie without manual env edits.',
      agentBannerAction: 'Configure Now',
      footerDisclaimer: 'API requests are relayed as-is; generated outputs do not represent our views. Comply with local laws and acceptable use policies.',
      agents: {
        claudeDesc: 'Anthropic terminal coding agent with native prompt caching support.',
        codexDesc: 'OpenAI CLI and desktop coding agent using the Responses API.',
        geminiDesc: 'Google open-source CLI agent over native Gemini protocols.',
        grokDesc: 'xAI terminal coding CLI with automatic endpoint configuration.',
        opencodeDesc: 'Open-source multi-model terminal TUI with flexible routing.',
        moreTitle: 'More Agents & Clients',
        moreDesc: 'Includes Cursor, VS Code, OpenClaw, Chatbox, Cherry Studio, and more.'
      }
    }
  },

  // Key Usage Query Page
  keyUsage: {
    title: 'API Key Usage',
    subtitle: 'Enter your API Key to view real-time spending and usage status',
    placeholder: 'sk-ant-mirror-xxxxxxxxxxxx',
    query: 'Query',
    querying: 'Querying...',
    privacyNote: 'Your Key is processed locally in the browser and will not be stored',
    dateRange: 'Date Range:',
    dateRangeToday: 'Today',
    dateRange7d: '7 Days',
    dateRange30d: '30 Days',
    dateRange90d: '90 Days',
    dateRangeCustom: 'Custom',
    apply: 'Apply',
    used: 'Used',
    detailInfo: 'Detail Information',
    tokenStats: 'Token Statistics',
    dailyDetail: 'Daily Detail',
    modelStats: 'Model Usage Statistics',
    // Table headers
    date: 'Date',
    model: 'Model',
    requests: 'Requests',
    inputTokens: 'Input Tokens',
    outputTokens: 'Output Tokens',
    cacheCreationTokens: 'Cache Creation',
    cacheReadTokens: 'Cache Read',
    cacheWriteTokens: 'Cache Write',
    totalTokens: 'Total Tokens',
    cost: 'Cost',
    // Status
    quotaMode: 'Key Quota Mode',
    walletBalance: 'Wallet Balance',
    // Ring card titles
    totalQuota: 'Cumulative Quota',
    limit5h: '5-Hour Limit',
    keyDailyQuota: 'Daily quota (resets at 00:00 Beijing time)',
    limitDaily: 'Daily Limit',
    limit7d: '7-Day Limit',
    limitWeekly: 'Weekly Limit',
    limitMonthly: 'Monthly Limit',
    // Detail rows
    remainingQuota: 'Remaining Quota',
    expiresAt: 'Expires At',
    todayExpires: '(expires today)',
    daysLeft: '({days} days)',
    usedQuota: 'Used Quota',
    resetNow: 'Resetting soon',
    subscriptionType: 'Subscription Type',
    billingType: 'Billing Type',
    subscriptionExpires: 'Subscription Expires',
    // Usage stat cells
    todayRequests: 'Today Requests',
    todayInputTokens: 'Today Input',
    todayOutputTokens: 'Today Output',
    todayTokens: 'Today Tokens',
    todayCacheCreation: 'Today Cache Creation',
    todayCacheRead: 'Today Cache Read',
    todayCost: 'Today Cost',
    rpmTpm: 'RPM / TPM',
    totalRequests: 'Total Requests',
    totalInputTokens: 'Total Input',
    totalOutputTokens: 'Total Output',
    totalTokensLabel: 'Total Tokens',
    totalCacheCreation: 'Total Cache Creation',
    totalCacheRead: 'Total Cache Read',
    totalCost: 'Total Cost',
    avgDuration: 'Avg Duration',
    // Messages
    enterApiKey: 'Please enter an API Key',
    querySuccess: 'Query successful',
    queryFailed: 'Query failed',
    queryFailedRetry: 'Query failed, please try again later',
    noDailyUsage: 'No daily usage data',
  },

  // Setup Wizard
  setup: {
    title: 'Sub2API Setup',
    description: 'Configure your Sub2API instance',
    database: {
      title: 'Database Configuration',
      description: 'Connect to your PostgreSQL database',
      host: 'Host',
      port: 'Port',
      username: 'Username',
      password: 'Password',
      databaseName: 'Database Name',
      sslMode: 'SSL Mode',
      passwordPlaceholder: 'Password',
      ssl: {
        disable: 'Disable',
        require: 'Require',
        verifyCa: 'Verify CA',
        verifyFull: 'Verify Full'
      }
    },
    redis: {
      title: 'Redis Configuration',
      description: 'Connect to your Redis server',
      host: 'Host',
      port: 'Port',
      username: 'Username (optional)',
      password: 'Password (optional)',
      database: 'Database',
      usernamePlaceholder: 'Leave empty for default user',
      passwordPlaceholder: 'Password',
      enableTls: 'Enable TLS',
      enableTlsHint: 'Use TLS when connecting to Redis (public CA certs)'
    },
    admin: {
      title: 'Admin Account',
      description: 'Create your administrator account',
      email: 'Email',
      password: 'Password',
      confirmPassword: 'Confirm Password',
      passwordPlaceholder: 'Min 8 characters',
      confirmPasswordPlaceholder: 'Confirm password',
      passwordMismatch: 'Passwords do not match'
    },
    ready: {
      title: 'Ready to Install',
      description: 'Review your configuration and complete setup',
      database: 'Database',
      redis: 'Redis',
      adminEmail: 'Admin Email'
    },
    status: {
      testing: 'Testing...',
      success: 'Connection Successful',
      testConnection: 'Test Connection',
      installing: 'Installing...',
      completeInstallation: 'Complete Installation',
      completed: 'Installation completed!',
      redirecting: 'Redirecting to login page...',
      restarting: 'Service is restarting, please wait...',
      timeout: 'Service restart is taking longer than expected. Please refresh the page manually.'
    }
  },

  // Common
}
